// Package rulesync 实现远程规则包订阅同步：从外部 URL 拉取规则包内容，
// 经 SHA-256 校验后按格式（seclang/yaml）导入既有规则链路并触发热重载。
//
// 归属契约：dev/docs/batch-plan-20261229.md §2.1/§4.4（代理 F）。
// 本包不持有 HTTP 路由；管理面 handler（internal/admin/handler/rulepacks.go）
// 与计划任务钩子（tasks.RulePackSyncRunner）经 Sync / SyncParams 消费本包。
//
// 复用说明（契约 4.4：不得改动 rules_ops.go / seclang.go 本体，且 handler
// 反向依赖本包导致无法 import，故按「核心解析/落库函数本地对应实现」处理）：
//   - seclang：编译校验直接复用 internal/detect.ValidateSecLang；落盘与落库
//     方式对应 handler.SecLangImport（internal/admin/handler/seclang.go）：
//     写 data/seclang/<slug>.conf → 按 slug upsert seclang_packages →
//     InvalidateCRS 强制重建 CRS 引擎；
//   - yaml：对应 handler.RuleImport（internal/admin/handler/rules_ops.go）
//     的 merge 语义：按规则 ID upsert，更新分支不改 enabled（保留用户启停），
//     字段缺省值（targets/action/priority/group/mode/vendor/source/score）
//     与条目校验规则逐条一致。
//   - 幂等：seclang 以订阅名派生的 slug 唯一键去重（唯一索引），yaml 以规则
//     ID 主键去重；同一订阅重复同步只更新不重复建。
package rulesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"gowaf/internal/detect"
	"gowaf/internal/runtime"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

/* ============================================================ 常量与注入点 */

const (
	// maxPackBytes 单个规则包体积上限：32MB（契约 4.4）。
	maxPackBytes = 32 << 20
	// fetchTimeout 单次下载超时：10 秒（契约 4.4）。
	fetchTimeout = 10 * time.Second
	// UserAgent 下载请求的 UA 标识（契约 4.4：UA 标识 gowaf-rulesync）。
	UserAgent = "gowaf-rulesync"
	// maxErrMsgLen rulepacks.last_error 截断长度（字符数，契约：截断 512）。
	maxErrMsgLen = 512
)

// SyncResult 一次同步的结果汇总，形状对应契约 4.4 响应 {"ok","error","imported"}。
type SyncResult struct {
	OK       bool   `json:"ok"`       // 本次涉及的规则包是否全部同步成功
	Err      string `json:"error"`    // 首个错误摘要；全部成功时为空
	Imported int    `json:"imported"` // 累计导入的规则条数
}

// FetchPack 下载实现注入点：默认 defaultFetchPack。单测经 httptest.Server
// 替换以验证下载/校验/落库全链路；集成方一般无需触碰。
var FetchPack = defaultFetchPack

// ReloadAfterImport 导入后重载注入点：默认 rt.Reload(context.Background())，
// 与既有导入 handler 的 reloadAfterWrite 语义一致（数据已落库，重载失败不
// 回滚）；单测替换为计数桩，避免在测试里做全量引擎重建。
var ReloadAfterImport = func(rt *runtime.Runtime) error {
	return rt.Reload(context.Background())
}

// defaultFetchPack 下载规则包内容：10s 超时、≤32MB、UA=gowaf-rulesync。
// 参数 ctx：调用方上下文（叠加下载超时）；rawURL：规则包下载地址。
// 返回 ([]byte, error)：包内容；构造请求、网络失败、非 200、超限或空包返回错误。
func defaultFetchPack(ctx context.Context, rawURL string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("构造下载请求失败: %w", err)
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载规则包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载规则包失败: HTTP %d", resp.StatusCode)
	}
	// 多读 1 字节用于识别超限，避免整包读入内存后才判断
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPackBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取规则包内容失败: %w", err)
	}
	if len(body) > maxPackBytes {
		return nil, fmt.Errorf("规则包超过 %dMB 上限", maxPackBytes>>20)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("规则包内容为空")
	}
	return body, nil
}

/* ============================================================ 同步入口 */

// Sync 同步规则包（契约 4.4 逐字签名）。packID>0 同步指定订阅（不校验
// enabled，显式触发优先）；packID=0 同步全部 enabled=1 的订阅。
//
// 流程：读 rulepacks → 逐包 FetchPack 下载（10s/32MB/UA）→ sha256 非空时
// hex 校验（失败即拒）→ 按 format 导入（seclang/yaml）→ 成功回写
// last_sync_at 并清 last_error，失败写 last_error（截断 512）→ 任一包导入
// 成功后触发一次 ReloadAfterImport。
//
// 幂等：seclang 按订阅名派生的 slug upsert（覆盖 .conf 与元信息），yaml 按
// 规则 ID upsert（merge：更新不改 enabled）；重复同步不产生重复规则。
//
// 返回 (SyncResult, error)：包级失败（下载/校验/导入）记入对应包的
// last_error 并汇总在结果中，error 返回 nil；数据库不可用等硬错误返回
// error。导入成功但重载失败时数据已落库，同样以 error 上报由调用方决定重试。
func Sync(ctx context.Context, rt *runtime.Runtime, packID uint) (SyncResult, error) {
	var result SyncResult
	if rt == nil || rt.Store == nil {
		return result, fmt.Errorf("runtime 未装配")
	}
	db := rt.Store.Gorm()
	var packs []model.RulePack
	q := db.Order("id ASC")
	if packID > 0 {
		q = q.Where("id = ?", packID)
	} else {
		q = q.Where("enabled = 1")
	}
	if err := q.Find(&packs).Error; err != nil {
		return result, err
	}
	if len(packs) == 0 {
		if packID > 0 {
			result.Err = "规则包不存在"
			return result, nil
		}
		result.OK = true // 没有启用中的订阅，视为空转成功
		return result, nil
	}

	var fails []string
	needReload := false
	for _, pack := range packs {
		imp, err := syncOne(ctx, rt, pack)
		if err != nil {
			markFailed(rt, pack.ID, err.Error())
			fails = append(fails, pack.Name+": "+err.Error())
			continue
		}
		markSynced(rt, pack.ID)
		result.Imported += imp
		needReload = true
	}

	if len(fails) > 0 {
		result.OK = false
		result.Err = strings.Join(fails, "; ")
	} else {
		result.OK = true
	}

	if needReload {
		// 重载失败不改写各包 last_error（导入本身是成功的），仅上报调用方
		if err := ReloadAfterImport(rt); err != nil {
			return result, fmt.Errorf("规则已导入但重载失败: %w", err)
		}
	}
	return result, nil
}

// SyncParams 计划任务钩子包装（契约 2.1：tasks.RulePackSyncRunner 直接调用）。
// 从 params["packID"] 解析包 ID（0/缺省=全部启用包），同步一次并返回错误。
// packID 兼容 JSON 解码常见的 float64 / json.Number / 字符串等形态。
func SyncParams(rt *runtime.Runtime, params map[string]any) error {
	var packID uint
	if v, ok := params["packID"]; ok && v != nil {
		n, err := toUint(v)
		if err != nil {
			return fmt.Errorf("packID 必须为数字: %w", err)
		}
		packID = n
	}
	_, err := Sync(context.Background(), rt, packID)
	return err
}

// toUint 把钩子参数转成包 ID。接受整型/浮点（须为非负整数值）/数字字符串。
func toUint(v any) (uint, error) {
	switch n := v.(type) {
	case uint:
		return n, nil
	case int:
		if n < 0 {
			return 0, fmt.Errorf("负数 %d", n)
		}
		return uint(n), nil
	case int64:
		if n < 0 {
			return 0, fmt.Errorf("负数 %d", n)
		}
		return uint(n), nil
	case float64:
		if n < 0 || n != float64(uint(n)) {
			return 0, fmt.Errorf("非合法包 ID %v", n)
		}
		return uint(n), nil
	case json.Number:
		i, err := n.Int64()
		if err != nil || i < 0 {
			return 0, fmt.Errorf("非合法包 ID %s", n.String())
		}
		return uint(i), nil
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		if err != nil || i < 0 {
			return 0, fmt.Errorf("非合法包 ID %q", n)
		}
		return uint(i), nil
	default:
		return 0, fmt.Errorf("不支持的类型 %T", v)
	}
}

// syncOne 同步单个订阅：下载 → sha256 校验 → 按 format 导入。返回导入条数。
func syncOne(ctx context.Context, rt *runtime.Runtime, pack model.RulePack) (int, error) {
	body, err := FetchPack(ctx, pack.SourceURL)
	if err != nil {
		return 0, err
	}
	if want := strings.ToLower(strings.TrimSpace(pack.SHA256)); want != "" {
		sum := sha256.Sum256(body)
		got := hex.EncodeToString(sum[:])
		if got != want {
			return 0, fmt.Errorf("sha256 校验失败: 期望 %s 实得 %s", want, got)
		}
	}
	switch pack.Format {
	case "seclang":
		return importSeclang(rt, pack, string(body))
	case "yaml":
		return importYAML(rt, pack, string(body))
	default:
		return 0, fmt.Errorf("未知格式 %q（仅支持 seclang/yaml）", pack.Format)
	}
}

// markSynced 同步成功：回写 last_sync_at 并清 last_error。
func markSynced(rt *runtime.Runtime, id uint) {
	now := store.NowMS()
	_ = rt.Store.Gorm().Model(&model.RulePack{}).Where("id = ?", id).
		Updates(map[string]any{"last_sync_at": now, "last_error": "", "updated_at": now}).Error
}

// markFailed 同步失败：写 last_error（截断 512 字符，契约要求）。
func markFailed(rt *runtime.Runtime, id uint, msg string) {
	_ = rt.Store.Gorm().Model(&model.RulePack{}).Where("id = ?", id).
		Updates(map[string]any{"last_error": truncateErrMsg(msg), "updated_at": store.NowMS()}).Error
}

// truncateErrMsg 按字符数截断错误信息，保留完整 UTF-8 序列。
func truncateErrMsg(msg string) string {
	if utf8.RuneCountInString(msg) <= maxErrMsgLen {
		return msg
	}
	runes := []rune(msg)
	return string(runes[:maxErrMsgLen])
}

/* ============================================================ seclang 导入 */

// slugRe 清洗包名为安全文件名片段（仅小写字母/数字/连字符）。
// 与 handler.seclang.go 的 slugify 对应；因 handler → rulesync 依赖方向
// 不能复用，故本地实现，清洗规则保持一致。
var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// slugify 由订阅名派生 seclang 包 slug：非法字符替换为连字符、去首尾、
// 截断 60 字符；全非法时退化为时间戳（与 handler 版一致，保证有值可用）。
func slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = slugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return fmt.Sprintf("pkg-%d", store.NowMS())
	}
	if len(s) > 60 {
		s = s[:60] // 清洗后仅含 ASCII，直接按字节截断
	}
	return s
}

// importSeclang 按 handler.SecLangImport 的落库方式导入 SecLang 包：
// 编译校验（复用 detect.ValidateSecLang，任何一条编译不过整包拒绝）→
// 落盘 data/seclang/<slug>.conf → 按 slug upsert seclang_packages（重名即
// 更新，不重复建，slug 有唯一索引兜底）→ InvalidateCRS 强制下次 Reload
// 重建 CRS 引擎（与 handler 一致，防止 reloadCRS 因参数未变而跳过）。
// 与 handler 版的差异：enabled 沿用库中已有状态（订阅同步不改变用户启停），
// vendor/created_by 固定为 rulesync 便于追溯。
func importSeclang(rt *runtime.Runtime, pack model.RulePack, content string) (int, error) {
	count, err := detect.ValidateSecLang(content)
	if err != nil {
		return 0, fmt.Errorf("SecLang 编译失败: %w", err)
	}
	slug := slugify(pack.Name)
	dir := filepath.Join(rt.Cfg.BaseDir(), "seclang")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, fmt.Errorf("创建规则包目录失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, slug+".conf"), []byte(content), 0o644); err != nil {
		return 0, fmt.Errorf("写入规则包文件失败: %w", err)
	}

	db := rt.Store.Gorm()
	now := store.NowMS()
	var old model.SeclangPackage
	if db.Where("slug = ?", slug).First(&old).Error == nil {
		// slug 已存在：升级覆盖，只更新内容元信息，保留用户启停状态
		if err := db.Model(&model.SeclangPackage{}).Where("id = ?", old.ID).Updates(map[string]any{
			"name": pack.Name, "vendor": "rulesync", "rule_count": count,
			"last_error": "", "note": "规则包订阅同步: " + pack.Name, "updated_at": now,
		}).Error; err != nil {
			return 0, err
		}
	} else {
		row := model.SeclangPackage{
			Name: pack.Name, Slug: slug, Vendor: "rulesync", Version: "1",
			RuleCount: count, Enabled: 1, Note: "规则包订阅同步: " + pack.Name,
			CreatedBy: "rulesync", CreatedAt: now, UpdatedAt: now,
		}
		if err := db.Create(&row).Error; err != nil {
			// 并发兜底：slug 唯一索引冲突时退化为更新
			var dup model.SeclangPackage
			if db.Where("slug = ?", slug).First(&dup).Error == nil {
				if err := db.Model(&model.SeclangPackage{}).Where("id = ?", dup.ID).Updates(map[string]any{
					"name": pack.Name, "vendor": "rulesync", "rule_count": count,
					"last_error": "", "updated_at": now,
				}).Error; err != nil {
					return 0, err
				}
			} else {
				return 0, err
			}
		}
	}
	// 包内容可能变化，强制下次 Reload 重建 CRS 引擎（与 SecLangImport 一致）
	rt.InvalidateCRS()
	return count, nil
}

/* ============================================================ yaml 导入 */

// rulePackItem 与 handler.rules_ops.go 的 rulePackItem 字段一致（YAML 结构
// 对应 rules/builtin.yaml），因依赖方向不能复用而本地声明。
type rulePackItem struct {
	ID       string   `yaml:"id" json:"id"`             // 规则唯一标识（导入必填）
	Name     string   `yaml:"name" json:"name"`         // 规则名称（导入必填）
	Category string   `yaml:"category" json:"category"` // 分类（导入必填）
	Score    int      `yaml:"score" json:"score"`       // 命中分值；≤0 的新建规则回落 40
	Targets  []string `yaml:"targets" json:"targets"`   // 检测目标；空默认 path,query,body
	Keywords []string `yaml:"keywords" json:"keywords"` // 关键词列表
	Pattern  string   `yaml:"pattern" json:"pattern"`   // 正则表达式
	Action   string   `yaml:"action" json:"action"`     // 处置；空默认 block
	Priority int      `yaml:"priority" json:"priority"` // 优先级；0 默认 100
	Remark   string   `yaml:"remark" json:"remark"`     // 备注
	Group    string   `yaml:"group" json:"group"`       // 分组；空归入 imported
	Mode     string   `yaml:"mode" json:"mode"`         // 模式；空默认 inherit
	Source   string   `yaml:"source" json:"source"`     // 来源；空标记 imported
	Vendor   string   `yaml:"vendor" json:"vendor"`     // 维护方
	Version  string   `yaml:"version" json:"version"`   // 版本号
	Enabled  *int     `yaml:"enabled" json:"enabled"`   // 启用指针：nil 视为启用；仅新建生效
}

// importYAML 按 handler.RuleImport 的 merge 语义导入 YAML 规则：按规则 ID
// upsert；更新分支不改 enabled（merge：保留用户启停），仅新建时采纳文件值。
// 单条校验/写库失败只跳过不中断；全部条目失败才视为整包失败。
// 返回 (导入条数, error)：解析失败、空文件或全部条目失败返回错误。
func importYAML(rt *runtime.Runtime, pack model.RulePack, content string) (int, error) {
	var items []rulePackItem
	if err := yaml.Unmarshal([]byte(content), &items); err != nil {
		return 0, fmt.Errorf("YAML 解析失败: %w", err)
	}
	if len(items) == 0 {
		return 0, fmt.Errorf("文件里没有规则")
	}

	db := rt.Store.Gorm()
	now := store.NowMS()
	imported := 0
	var errs []string

	for _, it := range items {
		it.ID = strings.TrimSpace(it.ID)
		if it.ID == "" || it.Name == "" || it.Category == "" {
			errs = append(errs, "缺少 id/name/category")
			continue
		}
		if msg := validateRuleItem(it); msg != "" {
			errs = append(errs, it.ID+": "+msg)
			continue
		}
		// 以下缺省值与 handler.RuleImport 逐条对应
		targets := strings.Join(it.Targets, ",")
		if targets == "" {
			targets = "path,query,body"
		}
		kws, _ := json.Marshal(it.Keywords)
		action := it.Action
		if action == "" {
			action = "block"
		}
		priority := it.Priority
		if priority == 0 {
			priority = 100
		}
		group := it.Group
		if group == "" {
			group = "imported"
		}
		mode := it.Mode
		if mode == "" {
			mode = "inherit"
		}
		vendor := it.Vendor
		if vendor == "" {
			vendor = "imported"
		}
		source := it.Source
		if source == "" {
			source = "imported"
		}

		var old model.Rule
		if db.Where("id = ?", it.ID).First(&old).Error == nil {
			// 更新分支：不改动 enabled，保留已有规则的启用状态（merge 语义）
			updates := map[string]any{
				"name": it.Name, "category": it.Category, "score": it.Score,
				"targets": targets, "keywords": string(kws), "pattern": it.Pattern,
				"action": action, "priority": priority, "remark": it.Remark,
				"rule_group": group, "mode": mode, "vendor": vendor,
				"source": source, "version": it.Version, "updated_at": now,
			}
			if it.Score <= 0 {
				delete(updates, "score") // 文件未给有效分值时保留库中原分值
			}
			if err := db.Model(&model.Rule{}).Where("id = ?", it.ID).Updates(updates).Error; err != nil {
				errs = append(errs, it.ID+": "+err.Error())
				continue
			}
			imported++
			continue
		}
		enabled := 1
		if it.Enabled != nil {
			enabled = *it.Enabled // 仅新建规则时尊重文件里的启用状态
		}
		row := model.Rule{
			ID: it.ID, Name: it.Name, Category: it.Category, Score: it.Score,
			Targets: targets, Keywords: string(kws), Pattern: it.Pattern,
			Action: action, Enabled: enabled, Builtin: 0, Priority: priority,
			Remark: it.Remark, UpdatedAt: now, Source: source, Vendor: vendor,
			Version: it.Version, Group: group, Mode: mode,
		}
		if row.Score <= 0 {
			row.Score = 40
		}
		if err := db.Create(&row).Error; err != nil {
			errs = append(errs, it.ID+": "+err.Error())
			continue
		}
		imported++
	}

	if imported == 0 && len(errs) > 0 {
		if len(errs) > 3 {
			errs = errs[:3]
		}
		return 0, fmt.Errorf("全部条目导入失败: %s", strings.Join(errs, "; "))
	}
	return imported, nil
}

// validateRuleItem 对应 handler.rules.go validateRule 的校验规则（正则可编译、
// 关键词与正则至少其一、action/mode 枚举、检测目标白名单），因依赖方向不能
// 复用而本地实现。返回空串表示通过。
func validateRuleItem(it rulePackItem) string {
	if it.Pattern != "" {
		pattern := it.Pattern
		if !strings.HasPrefix(pattern, "(?i)") {
			pattern = "(?i)" + pattern // 与检测引擎行为一致，默认大小写不敏感
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return "正则编译失败: " + err.Error()
		}
	}
	if it.Pattern == "" && len(it.Keywords) == 0 {
		return "关键词与正则至少填一个"
	}
	if it.Action != "" && it.Action != "block" && it.Action != "challenge" && it.Action != "log" && it.Action != "ban" {
		return "action 只能是 block/challenge/log/ban"
	}
	if it.Mode != "" && it.Mode != "inherit" && it.Mode != "log" && it.Mode != "block" {
		return "mode 只能是 inherit/log/block"
	}
	for _, t := range it.Targets {
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "path", "query", "body", "header", "cookie", "ua": // 合法检测目标
		default:
			return "未知检测目标: " + t
		}
	}
	return ""
}
