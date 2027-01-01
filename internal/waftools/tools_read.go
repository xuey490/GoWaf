package waftools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gowaf/internal/detect"
	"gowaf/internal/guard"
	"gowaf/internal/store/model"
)

// 注册只读工具（low）。写工具见 tools_write.go；ai_* 工具由 internal/ai 注册。
func init() {
	registerReadTools()
	registerWriteTools()
}

// rangeMS 把 15m/1h/6h/24h/7d/30d 档位换算为毫秒，非法值回落 24h。
func rangeMS(r string) int64 {
	const msPerHour = int64(3600 * 1000)
	switch r {
	case "15m":
		return 15 * 60 * 1000
	case "1h":
		return msPerHour
	case "6h":
		return 6 * msPerHour
	case "7d":
		return 7 * 24 * msPerHour
	case "30d":
		return 30 * 24 * msPerHour
	default:
		return 24 * msPerHour
	}
}

// mustJSON 把任意值打包成 JSON RawMessage（失败时回退 null，工具输出恒为合法 JSON）。
func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

// argsOf 把 arguments 解析到目标结构；空参数按零值处理。
func argsOf(args json.RawMessage, dst any) error {
	if len(args) == 0 {
		return nil
	}
	return json.Unmarshal(args, dst)
}

// registerReadTools 注册全部只读工具。
func registerReadTools() {
	Register(Def{
		Name: "waf_overview", Risk: RiskLow, Perm: "read",
		Description: "获取 WAF 仪表盘总览：请求总量、放行/拦截/挑战数与当前生效封禁数，可按站点与时间范围过滤。",
		InputSchema: `{"type":"object","properties":{"site":{"type":"string","description":"站点名，可选"},"range":{"type":"string","description":"15m/1h/6h/24h/7d/30d，默认 24h"}}}`,
		Handler:     handleOverview,
	})
	Register(Def{
		Name: "waf_events", Risk: RiskLow, Perm: "read",
		Description: "分页查询安全事件（第一页 20 条）：时间、站点、IP、路径、动作、评分与命中规则，支持按站点/动作/关键词/时间范围过滤。",
		InputSchema: `{"type":"object","properties":{"site":{"type":"string"},"action":{"type":"string","description":"block/challenge/log/pass"},"keyword":{"type":"string","description":"匹配路径/UA/IP/规则"},"range":{"type":"string","description":"15m/1h/6h/24h/7d/30d"}}}`,
		Handler:     handleEvents,
	})
	Register(Def{
		Name: "waf_event_detail", Risk: RiskLow, Perm: "read",
		Description: "按 ID 查询单条安全事件的完整详情。",
		InputSchema: `{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}}}`,
		Handler:     handleEventDetail,
	})
	Register(Def{
		Name: "waf_event_context", Risk: RiskLow, Perm: "read",
		Description: "查询单条事件同 IP 在前后 10 分钟内的行为序列（最多 30 条，去重路径），用于判断是否为扫描/试探。",
		InputSchema: `{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}}}`,
		Handler:     handleEventContext,
	})
	Register(Def{
		Name: "waf_ip_profile", Risk: RiskLow, Perm: "read",
		Description: "按 IP 聚合近 24h 行为画像：请求量、动作分布、类别分布、属地、JA4、当前是否被封禁、是否白名单、近 24h 被标记误报的次数。",
		InputSchema: `{"type":"object","required":["ip"],"properties":{"ip":{"type":"string"},"site":{"type":"string"}}}`,
		Handler:     handleIPProfile,
	})
	Register(Def{
		Name: "waf_bans", Risk: RiskLow, Perm: "read",
		Description: "分页查询当前生效的 IP 封禁记录（第一页 50 条）。",
		InputSchema: `{"type":"object","properties":{"site":{"type":"string"}}}`,
		Handler:     handleBans,
	})
	Register(Def{
		Name: "waf_rules", Risk: RiskLow, Perm: "read",
		Description: "分页查询检测规则（第一页 50 条）：ID、名称、分类、动作、模式与命中统计。",
		InputSchema: `{"type":"object","properties":{"keyword":{"type":"string"},"category":{"type":"string"},"enabled":{"type":"string","description":"1/0"}}}`,
		Handler:     handleRules,
	})
	Register(Def{
		Name: "waf_rule_test", Risk: RiskLow, Perm: "read",
		Description: "用模拟请求干跑规则检测（不转发不落库），返回评分、动作与命中明细；验证建议规则时必须先调用本工具。",
		InputSchema: `{"type":"object","required":["method","path"],"properties":{"method":{"type":"string"},"path":{"type":"string"},"query":{"type":"string"},"body":{"type":"string"},"headers":{"type":"object","additionalProperties":{"type":"string"}}}}`,
		Handler:     handleRuleTest,
	})
	Register(Def{
		Name: "waf_exceptions", Risk: RiskLow, Perm: "read",
		Description: "列出规则例外（误报治理）：站点、规则、路径前缀与参数。",
		InputSchema: `{"type":"object","properties":{}}`,
		Handler:     handleExceptions,
	})
	Register(Def{
		Name: "waf_sites", Risk: RiskLow, Perm: "read",
		Description: "列出全部受保护站点：名称、域名、上游与启用状态。",
		InputSchema: `{"type":"object","properties":{}}`,
		Handler:     handleSites,
	})
	Register(Def{
		Name: "ai_assessments_list", Risk: RiskLow, Perm: "ai:operate",
		Description: "列出最近的 AI 事件评估（第一页 50 条）：结论、置信度、攻击类型与状态。",
		InputSchema: `{"type":"object","properties":{"verdict":{"type":"string","description":"benign/suspicious/malicious"}}}`,
		Handler:     handleAssessmentsList,
	})
	Register(Def{
		Name: "ai_proposals_list", Risk: RiskLow, Perm: "ai:operate",
		Description: "列出 AI 规则建议（第一页 50 条）：类型、目标、状态与观察期。",
		InputSchema: `{"type":"object","properties":{"status":{"type":"string","description":"pending/applied/observing/promoted/rolled_back/rejected"}}}`,
		Handler:     handleProposalsList,
	})
}

// ===== 只读工具实现 =====

// handleOverview 统计时间范围内的动作分布与封禁总数。
func handleOverview(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Site  string `json:"site"`
		Range string `json:"range"`
	}
	if err := argsOf(args, &in); err != nil {
		return nil, err
	}
	since := time.Now().UnixMilli() - rangeMS(in.Range)
	q := env.Store.Gorm().WithContext(ctx).Model(&model.Event{}).Where("ts >= ?", since)
	if in.Site != "" {
		q = q.Where("site = ?", in.Site)
	}
	var total, blocked, challenged, passed int64
	type actRow struct {
		Action string
		Count  int64
	}
	var acts []actRow
	if err := q.Select("action, count(*) as count").Group("action").Scan(&acts).Error; err != nil {
		return nil, err
	}
	for _, a := range acts {
		total += a.Count
		switch a.Action {
		case "block":
			blocked = a.Count
		case "challenge":
			challenged = a.Count
		case "pass":
			passed = a.Count
		}
	}
	var bans int64
	now := store_nowMS()
	if err := env.Store.Gorm().WithContext(ctx).Model(&model.Ban{}).
		Where("released_at = 0 AND (expires_at = 0 OR expires_at > ?)", now).Count(&bans).Error; err != nil {
		return nil, err
	}
	return mustJSON(map[string]any{
		"site": in.Site, "range": in.Range, "total": total, "blocked": blocked,
		"challenged": challenged, "passed": passed, "activeBans": bans,
	}), nil
}

// eventBrief 事件列表的紧凑输出。
type eventBrief struct {
	ID         uint     `json:"id"`
	TS         int64    `json:"ts"`
	Site       string   `json:"site"`
	IP         string   `json:"ip"`
	Country    string   `json:"country"`
	Method     string   `json:"method"`
	Path       string   `json:"path"`
	Query      string   `json:"query"`
	Status     int      `json:"status"`
	Action     string   `json:"action"`
	Score      int      `json:"score"`
	Categories []string `json:"categories"`
	RuleIDs    []string `json:"ruleIds"`
	UA         string   `json:"ua"`
	JA4        string   `json:"ja4"`
}

// briefOf 把事件模型转成紧凑输出。
func briefOf(e model.Event) eventBrief {
	return eventBrief{ID: e.ID, TS: e.TS, Site: e.Site, IP: e.ClientIP, Country: e.Country,
		Method: e.Method, Path: e.Path, Query: e.Query, Status: e.Status, Action: e.Action,
		Score: e.Score, Categories: model.ParseStrings(e.Categories), RuleIDs: model.ParseStrings(e.RuleIDs),
		UA: e.UA, JA4: e.JA4}
}

// handleEvents 按过滤条件查事件列表（第一页 20 条）。
func handleEvents(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Site    string `json:"site"`
		Action  string `json:"action"`
		Keyword string `json:"keyword"`
		Range   string `json:"range"`
	}
	if err := argsOf(args, &in); err != nil {
		return nil, err
	}
	since := time.Now().UnixMilli() - rangeMS(in.Range)
	q := env.Store.Gorm().WithContext(ctx).Model(&model.Event{}).Where("ts >= ?", since)
	if in.Site != "" {
		q = q.Where("site = ?", in.Site)
	}
	if in.Action != "" {
		q = q.Where("action = ?", in.Action)
	}
	if in.Keyword != "" {
		kw := "%" + in.Keyword + "%"
		q = q.Where("path LIKE ? OR query LIKE ? OR client_ip LIKE ? OR ua LIKE ?", kw, kw, kw, kw)
	}
	var rows []model.Event
	if err := q.Order("ts DESC").Limit(20).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]eventBrief, 0, len(rows))
	for _, r := range rows {
		out = append(out, briefOf(r))
	}
	return mustJSON(out), nil
}

// handleEventDetail 单事件详情。
func handleEventDetail(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		ID uint `json:"id"`
	}
	if err := argsOf(args, &in); err != nil || in.ID == 0 {
		return nil, fmt.Errorf("缺少参数 id")
	}
	var e model.Event
	if err := env.Store.Gorm().WithContext(ctx).First(&e, in.ID).Error; err != nil {
		return nil, fmt.Errorf("事件不存在: %d", in.ID)
	}
	return mustJSON(briefOf(e)), nil
}

// handleEventContext 同 IP 前后 10 分钟行为序列（去重路径，最多 30 条）。
func handleEventContext(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		ID uint `json:"id"`
	}
	if err := argsOf(args, &in); err != nil || in.ID == 0 {
		return nil, fmt.Errorf("缺少参数 id")
	}
	var ev model.Event
	if err := env.Store.Gorm().WithContext(ctx).First(&ev, in.ID).Error; err != nil {
		return nil, fmt.Errorf("事件不存在: %d", in.ID)
	}
	window := int64(10 * 60 * 1000)
	var rows []model.Event
	if err := env.Store.Gorm().WithContext(ctx).
		Where("client_ip = ? AND ts BETWEEN ? AND ?", ev.ClientIP, ev.TS-window, ev.TS+window).
		Order("ts").Limit(30).Find(&rows).Error; err != nil {
		return nil, err
	}
	type line struct {
		TS     int64  `json:"ts"`
		Path   string `json:"path"`
		Status int    `json:"status"`
		Action string `json:"action"`
		Score  int    `json:"score"`
	}
	seen := map[string]bool{}
	out := make([]line, 0, len(rows))
	for _, r := range rows {
		if seen[r.Path] {
			continue
		}
		seen[r.Path] = true
		out = append(out, line{TS: r.TS, Path: r.Path, Status: r.Status, Action: r.Action, Score: r.Score})
	}
	return mustJSON(out), nil
}

// handleIPProfile 按 IP 聚合 24h 画像与封禁/白名单状态。
func handleIPProfile(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		IP   string `json:"ip"`
		Site string `json:"site"`
	}
	if err := argsOf(args, &in); err != nil || in.IP == "" {
		return nil, fmt.Errorf("缺少参数 ip")
	}
	since := time.Now().UnixMilli() - 24*3600*1000
	q := env.Store.Gorm().WithContext(ctx).Model(&model.Event{}).
		Where("client_ip = ? AND ts >= ?", in.IP, since)
	if in.Site != "" {
		q = q.Where("site = ?", in.Site)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	type cnt struct {
		K string
		C int64
	}
	var byAction []cnt
	base := env.Store.Gorm().WithContext(ctx).Model(&model.Event{}).
		Where("client_ip = ? AND ts >= ?", in.IP, since)
	if err := base.Select("action as k, count(*) as c").Group("action").Scan(&byAction).Error; err != nil {
		return nil, err
	}
	var last model.Event
	_ = env.Store.Gorm().WithContext(ctx).Where("client_ip = ?", in.IP).Order("ts DESC").First(&last).Error
	now := store_nowMS()
	var ban model.Ban
	banned := false
	if err := env.Store.Gorm().WithContext(ctx).
		Where("ip = ? AND released_at = 0 AND (expires_at = 0 OR expires_at > ?)", in.IP, now).
		Order("id DESC").First(&ban).Error; err == nil {
		banned = true
	}
	whitelisted := false
	if addr, ok := guard.ParseIP(in.IP); ok {
		whitelisted = env.RT.IPList().IsWhitelisted(addr, in.Site) || env.RT.IPList().IsWhitelistedAnywhere(addr)
	}
	var dismissed int64
	_ = env.Store.Gorm().WithContext(ctx).Model(&model.AIAssessment{}).
		Where("ip = ? AND status = ? AND created_at >= ?", in.IP, "false_positive", since).
		Count(&dismissed).Error
	return mustJSON(map[string]any{
		"ip": in.IP, "requests24h": total, "byAction": byAction,
		"country": last.Country, "ua": last.UA, "ja4": last.JA4,
		"banned": banned, "whitelisted": whitelisted, "dismissed24h": dismissed,
	}), nil
}

// handleBans 当前生效封禁（第一页 50 条）。
func handleBans(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Site string `json:"site"`
	}
	if err := argsOf(args, &in); err != nil {
		return nil, err
	}
	now := store_nowMS()
	q := env.Store.Gorm().WithContext(ctx).Model(&model.Ban{}).
		Where("released_at = 0 AND (expires_at = 0 OR expires_at > ?)", now)
	if in.Site != "" {
		q = q.Where("site = ? OR scope = ?", in.Site, "global")
	}
	var rows []model.Ban
	if err := q.Order("id DESC").Limit(50).Find(&rows).Error; err != nil {
		return nil, err
	}
	return mustJSON(rows), nil
}

// handleRules 规则列表（第一页 50 条）。
func handleRules(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Keyword  string `json:"keyword"`
		Category string `json:"category"`
		Enabled  string `json:"enabled"`
	}
	if err := argsOf(args, &in); err != nil {
		return nil, err
	}
	q := env.Store.Gorm().WithContext(ctx).Model(&model.Rule{})
	if in.Keyword != "" {
		kw := "%" + in.Keyword + "%"
		q = q.Where("id LIKE ? OR name LIKE ?", kw, kw)
	}
	if in.Category != "" {
		q = q.Where("category = ?", in.Category)
	}
	if in.Enabled == "1" || in.Enabled == "0" {
		q = q.Where("enabled = ?", in.Enabled)
	}
	var rows []model.Rule
	if err := q.Order("priority, id").Limit(50).Find(&rows).Error; err != nil {
		return nil, err
	}
	return mustJSON(rows), nil
}

// handleRuleTest 干跑检测：method/path 必填，直接走 Engine.Test。
func handleRuleTest(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in detect.TestConfig
	if err := argsOf(args, &in); err != nil {
		return nil, err
	}
	in.Method = strings.ToUpper(strings.TrimSpace(in.Method))
	if in.Method == "" || in.Path == "" {
		return nil, fmt.Errorf("method 与 path 必填")
	}
	if !strings.HasPrefix(in.Path, "/") {
		in.Path = "/" + in.Path
	}
	return mustJSON(env.RT.Engine.Test(in)), nil
}

// handleExceptions 规则例外列表。
func handleExceptions(ctx context.Context, env *Env, _ json.RawMessage) (json.RawMessage, error) {
	var rows []model.RuleException
	if err := env.Store.Gorm().WithContext(ctx).Order("id DESC").Limit(50).Find(&rows).Error; err != nil {
		return nil, err
	}
	return mustJSON(rows), nil
}

// handleSites 站点列表。
func handleSites(ctx context.Context, env *Env, _ json.RawMessage) (json.RawMessage, error) {
	var rows []model.Site
	if err := env.Store.Gorm().WithContext(ctx).Order("id").Limit(100).Find(&rows).Error; err != nil {
		return nil, err
	}
	type siteOut struct {
		ID       uint   `json:"id"`
		Name     string `json:"name"`
		Hosts    string `json:"hosts"`
		Upstream string `json:"upstream"`
		Enabled  int    `json:"enabled"`
	}
	out := make([]siteOut, 0, len(rows))
	for _, s := range rows {
		out = append(out, siteOut{ID: s.ID, Name: s.Name, Hosts: s.Hosts, Upstream: s.Upstream, Enabled: s.Enabled})
	}
	return mustJSON(out), nil
}

// handleAssessmentsList 最近评估（第一页 50 条）。
func handleAssessmentsList(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Verdict string `json:"verdict"`
	}
	if err := argsOf(args, &in); err != nil {
		return nil, err
	}
	q := env.Store.Gorm().WithContext(ctx).Model(&model.AIAssessment{})
	if in.Verdict != "" {
		q = q.Where("verdict = ?", in.Verdict)
	}
	var rows []model.AIAssessment
	if err := q.Order("id DESC").Limit(50).Find(&rows).Error; err != nil {
		return nil, err
	}
	return mustJSON(rows), nil
}

// handleProposalsList 建议列表（第一页 50 条）。
func handleProposalsList(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		Status string `json:"status"`
	}
	if err := argsOf(args, &in); err != nil {
		return nil, err
	}
	q := env.Store.Gorm().WithContext(ctx).Model(&model.AIRuleProposal{})
	if in.Status != "" {
		q = q.Where("status = ?", in.Status)
	}
	var rows []model.AIRuleProposal
	if err := q.Order("id DESC").Limit(50).Find(&rows).Error; err != nil {
		return nil, err
	}
	return mustJSON(rows), nil
}

// store_nowMS 毫秒时间戳（store.NowMS 的包内别名，减少 import 行数无意义，
// 这里保留独立函数以便测试注入）。
func store_nowMS() int64 { return nowFunc() }

// nowFunc 可替换的时间源（测试用）。
var nowFunc = defaultNow

func defaultNow() int64 { return time.Now().UnixMilli() }
