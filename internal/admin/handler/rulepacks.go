package handler

// 规则包订阅管理（契约 4.4，归属代理 F）：
//   GET    /api/rulepacks            列表
//   POST   /api/rulepacks            创建（可 syncNow 立即同步一次）
//   PUT    /api/rulepacks/:id        更新（可 syncNow）
//   DELETE /api/rulepacks/:id        删除
//   POST   /api/rulepacks/:id/sync   立即同步
// 路由注册由集成方（H）在 router.go 完成；权限约定：读=登录，写=rule:write。
// 同步执行体在 internal/rulesync（Sync/SyncResult/SyncParams，契约 2.1/4.4）。

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gowaf/internal/admin/middleware"
	"gowaf/internal/admin/response"
	"gowaf/internal/rulesync"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// sha256HexRe 期望摘要格式：64 位十六进制（大小写均可，入库前统一小写）。
var sha256HexRe = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// rulePackInput 创建/更新规则包订阅的入参。
type rulePackInput struct {
	Name      string `json:"name"`      // 订阅名称（必填，≤64 字符）
	SourceURL string `json:"sourceUrl"` // 下载地址（仅 http/https）
	SHA256    string `json:"sha256"`    // 期望摘要（64 位 hex；空=不校验）
	Format    string `json:"format"`    // 包格式：seclang / yaml
	Enabled   *int   `json:"enabled"`   // 启用状态指针：nil 视为启用
	SyncNow   bool   `json:"syncNow"`   // true：保存后立即同步一次并回带结果
}

// validateRulePackInput 校验创建/更新入参（契约 4.4）：name 非空≤64、
// sourceUrl 必须 http/https、sha256 空或 64 位 hex、format∈seclang/yaml、
// enabled 0/1。返回可直接展示的错误文案，空串表示通过。
func validateRulePackInput(in *rulePackInput) string {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return "name 不能为空"
	}
	if len([]rune(name)) > 64 {
		return "name 不能超过 64 字符"
	}
	u, err := url.Parse(strings.TrimSpace(in.SourceURL))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return "sourceUrl 必须是 http/https 地址"
	}
	if sha := strings.TrimSpace(in.SHA256); sha != "" && !sha256HexRe.MatchString(sha) {
		return "sha256 必须是 64 位十六进制"
	}
	if in.Format != "seclang" && in.Format != "yaml" {
		return "format 只能是 seclang/yaml"
	}
	if in.Enabled != nil && *in.Enabled != 0 && *in.Enabled != 1 {
		return "enabled 只能是 0/1"
	}
	return ""
}

// RulePackList 返回规则包订阅列表。
// 路由：GET /api/rulepacks（需登录）。
// 参数 c：Gin 上下文。
// 返回：无（200 返回 {"list":[]model.RulePack}；数据库错误返回 500）。
func (s *Server) RulePackList(c *gin.Context) {
	var rows []model.RulePack
	if err := s.Store.Gorm().Order("id ASC").Find(&rows).Error; err != nil {
		s.failDB(c, err)
		return
	}
	response.OK(c, gin.H{"list": rows})
}

// RulePackCreate 创建规则包订阅；syncNow=true 时创建后立即同步一次并回带结果。
// 同名订阅拒绝重复创建：订阅名是 seclang slug 的派生来源，重名会互相覆盖。
// 路由：POST /api/rulepacks（写操作组，需 rule:write 权限）。
// 参数 c：Gin 上下文，JSON 正文为 rulePackInput。
// 返回：无（200 返回 {"row":订阅,"sync":同步结果（syncNow 时）}；参数非法 400，
// 重名 409，数据库错误 500）。
func (s *Server) RulePackCreate(c *gin.Context) {
	var in rulePackInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "参数格式错误")
		return
	}
	if msg := validateRulePackInput(&in); msg != "" {
		response.BadRequest(c, msg)
		return
	}
	name := strings.TrimSpace(in.Name)
	var cnt int64
	if err := s.Store.Gorm().Model(&model.RulePack{}).Where("name = ?", name).Count(&cnt).Error; err != nil {
		s.failDB(c, err)
		return
	}
	if cnt > 0 {
		response.Fail(c, 409, response.CodeConflict, "同名订阅已存在")
		return
	}
	enabled := 1
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := store.NowMS()
	row := model.RulePack{
		Name:      name,
		SourceURL: strings.TrimSpace(in.SourceURL),
		SHA256:    strings.ToLower(strings.TrimSpace(in.SHA256)),
		Format:    in.Format,
		Enabled:   enabled,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.Store.Gorm().Create(&row).Error; err != nil {
		s.failDB(c, err)
		return
	}
	c.Set(middleware.CtxAuditObj, "rulepack:create:"+strconv.FormatUint(uint64(row.ID), 10))
	out := gin.H{"row": row}
	if in.SyncNow {
		out["sync"] = s.syncRulePack(c, row.ID)
	}
	response.OK(c, out)
}

// RulePackUpdate 更新规则包订阅；syncNow=true 时更新后立即同步一次。
// 路由：PUT /api/rulepacks/:id（写操作组，需 rule:write 权限）。
// 参数 c：Gin 上下文，路径参数 id 为订阅 ID，JSON 正文为 rulePackInput。
// 返回：无（200 返回 {"row":订阅,"sync":同步结果（syncNow 时）}；参数非法或
// 订阅不存在 400，数据库错误 500）。
func (s *Server) RulePackUpdate(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效的订阅 ID")
		return
	}
	var in rulePackInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "参数格式错误")
		return
	}
	if msg := validateRulePackInput(&in); msg != "" {
		response.BadRequest(c, msg)
		return
	}
	var row model.RulePack
	if s.Store.Gorm().First(&row, id).Error != nil {
		response.BadRequest(c, "订阅不存在")
		return
	}
	enabled := row.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	updates := map[string]any{
		"name":       strings.TrimSpace(in.Name),
		"source_url": strings.TrimSpace(in.SourceURL),
		"sha256":     strings.ToLower(strings.TrimSpace(in.SHA256)),
		"format":     in.Format,
		"enabled":    enabled,
		"updated_at": store.NowMS(),
	}
	if err := s.Store.Gorm().Model(&model.RulePack{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		s.failDB(c, err)
		return
	}
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		s.failDB(c, err)
		return
	}
	c.Set(middleware.CtxAuditObj, "rulepack:update:"+strconv.FormatUint(id, 10))
	out := gin.H{"row": row}
	if in.SyncNow {
		out["sync"] = s.syncRulePack(c, row.ID)
	}
	response.OK(c, out)
}

// RulePackDelete 删除规则包订阅（只删订阅行，不回滚此前已导入的规则）。
// 路由：DELETE /api/rulepacks/:id（写操作组，需 rule:write 权限）。
// 参数 c：Gin 上下文，路径参数 id 为订阅 ID。
// 返回：无（200 返回 {"deleted":id}；ID 非法或订阅不存在 400，数据库错误 500）。
func (s *Server) RulePackDelete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效的订阅 ID")
		return
	}
	res := s.Store.Gorm().Delete(&model.RulePack{}, id)
	if res.Error != nil {
		s.failDB(c, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		response.BadRequest(c, "订阅不存在")
		return
	}
	c.Set(middleware.CtxAuditObj, "rulepack:delete:"+strconv.FormatUint(id, 10))
	response.OK(c, gin.H{"deleted": id})
}

// RulePackSync 立即同步指定订阅，结果形状对应契约 4.4：
// OK({"ok":bool,"error":string,"imported":n})。同步失败不回滚已有导入；
// 订阅不存在返回 400。
// 路由：POST /api/rulepacks/:id/sync（写操作组，需 rule:write 权限）。
// 参数 c：Gin 上下文，路径参数 id 为订阅 ID。
// 返回：无（200 返回 {"ok","error","imported"}；ID 非法或订阅不存在 400）。
func (s *Server) RulePackSync(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效的订阅 ID")
		return
	}
	var row model.RulePack
	if s.Store.Gorm().First(&row, id).Error != nil {
		response.BadRequest(c, "订阅不存在")
		return
	}
	out := s.syncRulePack(c, row.ID)
	c.Set(middleware.CtxAuditObj, "rulepack:sync:"+strconv.FormatUint(id, 10))
	response.OK(c, out)
}

// syncRulePack 执行一次同步并返回契约 4.4 的结果形状 {ok,error,imported}。
// RT 未装配（如单测只注入 Store）时以 error 形式回带，避免空指针 panic。
// 参数 c：Gin 上下文（超时沿用请求上下文）；id：订阅 ID。
// 返回：gin.H 形如 {"ok":bool,"error":string,"imported":int}。
func (s *Server) syncRulePack(c *gin.Context, id uint) gin.H {
	res, err := rulesync.Sync(c.Request.Context(), s.RT, id)
	if err != nil {
		return gin.H{"ok": false, "error": err.Error(), "imported": res.Imported}
	}
	return gin.H{"ok": res.OK, "error": res.Err, "imported": res.Imported}
}
