package ai

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"gowaf/internal/store/model"
	"gowaf/internal/waftools"
)

// Decision 门禁裁决结果。
type Decision string

const (
	DecideExecuted Decision = "executed" // 自动执行
	DecideDeferred Decision = "deferred" // 超出当前自主等级，生成待审批
	DecideDenied   Decision = "denied"   // 直接拒绝
)

// Decide 按自主等级 × 工具风险给出裁决；ban 类工具对 TTL/作用域有额外限制：
//
//	medium：临时封禁 ≤1h、仅站点作用域；永久封禁一律 deferred
//	high：临时封禁 ≤24h；永久封禁仍需 god
//
// critical 任何等级都 deferred（对应「极高危命令始终拦截」）。
func Decide(autonomy, risk, tool string, args json.RawMessage) Decision {
	if risk == waftools.RiskCritical {
		return DecideDeferred
	}
	switch autonomy {
	case AutonomyGod:
		return DecideExecuted
	case AutonomyHigh:
		if risk == waftools.RiskLow || risk == waftools.RiskMedium || risk == waftools.RiskHigh {
			return banGuard(autonomy, tool, args)
		}
		return DecideDeferred
	case AutonomyMedium:
		if risk == waftools.RiskLow || risk == waftools.RiskMedium {
			return banGuard(autonomy, tool, args)
		}
		return DecideDeferred
	default: // low：只自动执行只读
		if risk == waftools.RiskLow {
			return DecideExecuted
		}
		return DecideDeferred
	}
}

// banGuard 对封禁类工具按自主等级收紧 TTL 与作用域；非封禁工具直接放行。
func banGuard(autonomy, tool string, args json.RawMessage) Decision {
	if tool != "waf_ban_ip" || len(args) == 0 {
		return DecideExecuted
	}
	var in struct {
		TTL   int64  `json:"ttl"`
		Scope string `json:"scope"`
	}
	_ = json.Unmarshal(args, &in)
	permanent := in.TTL <= 0
	switch autonomy {
	case AutonomyMedium:
		if permanent || in.TTL > 3600 || in.Scope == "global" {
			return DecideDeferred
		}
	case AutonomyHigh:
		if permanent || in.TTL > 24*3600 {
			return DecideDeferred
		}
	}
	return DecideExecuted
}

// 硬排除的攻击类别白名单之外类型不自动封禁（unknown 需人工）。
var autoBlockCategories = map[string]bool{
	"scanner": true, "bruteforce": true, "rce": true, "sqli": true,
	"xss": true, "traversal": true, "upload": true,
}

// AutoBlockMaxTTL 返回自主等级允许的自动封禁上限（秒）。god 返回 0 表示允许永久。
func AutoBlockMaxTTL(autonomy string) int64 {
	switch autonomy {
	case AutonomyMedium:
		return 3600
	case AutonomyHigh:
		return 24 * 3600
	case AutonomyGod:
		return 0
	}
	return -1 // low：不允许自动封禁
}

// AutoBlockMinConfidence 返回自主等级下的自动封禁最低置信度。low 返回 2（永不满足）。
func AutoBlockMinConfidence(autonomy string) float64 {
	switch autonomy {
	case AutonomyMedium:
		return 0.90
	case AutonomyHigh:
		return 0.80
	case AutonomyGod:
		return 0.70
	}
	return 2
}

// AutoBlockGate 综合评估结论与策略，返回是否允许自动封禁及裁剪后的参数。
// 参数 hardExcluded：调用方已完成的硬排除检查结果（白名单/私网/控制台 IP/近误报）。
func AutoBlockGate(autonomy string, ass *model.AIAssessment, hardExcluded bool) (bool, string, int64, string) {
	if hardExcluded {
		return false, "命中硬排除清单", 0, ""
	}
	if ass.Verdict != "malicious" {
		return false, "评估结论非 malicious", 0, ""
	}
	minConf := AutoBlockMinConfidence(autonomy)
	if ass.Confidence < minConf {
		return false, fmt.Sprintf("置信度 %.2f 低于 %s 等级阈值 %.2f", ass.Confidence, autonomy, minConf), 0, ""
	}
	cat := strings.ToLower(ass.AttackType)
	if !autoBlockCategories[cat] {
		return false, "攻击类别 " + cat + " 不在自动封禁白名单", 0, ""
	}
	if strings.EqualFold(ass.FPRisk, "high") {
		return false, "误报风险 high", 0, ""
	}
	maxTTL := AutoBlockMaxTTL(autonomy)
	if maxTTL < 0 {
		return false, "当前自主等级不允许自动封禁", 0, ""
	}
	ttl := ass.BanTTLS
	if ttl < 60 {
		ttl = 3600
	}
	if maxTTL > 0 && ttl > maxTTL {
		ttl = maxTTL
	}
	scope := "site"
	if autonomy == AutonomyGod || autonomy == AutonomyHigh {
		if cat == "scanner" {
			scope = "global"
		}
	}
	return true, "", ttl, scope
}

// DefaultAutoBlockMinConfidence 自动接管封禁的默认最低置信度
// （ai.auto_block.min_confidence 缺省值，对应「置信度 ≥ 0.6 才允许封禁」）。
const DefaultAutoBlockMinConfidence = 0.6

// NormalizeAutoBlockMinConfidence 归一配置的置信度阈值：非法值回退默认，区间收紧到 [0.5, 1.0]。
func NormalizeAutoBlockMinConfidence(v float64) float64 {
	if v < 0.5 || v > 1 {
		if v > 1 {
			return 1
		}
		return DefaultAutoBlockMinConfidence
	}
	return v
}

// AutoContainGate 自动接管封禁门禁（内置工具 ai_auto_contain 使用）：
// 在评估结论、置信度阈值（可配置）、攻击类别白名单、误报风险之外，
// 额外要求评估给出有效证据项，并保证自动封禁始终是临时封禁
// （1h 兜底、上限 24h 且受自主等级上限收紧，绝不自动永久封禁）。
// 作用域固定为事件站点（site 为空时由 CreateAIBan 退化为全局）。
// 返回 (是否允许, 拒绝原因, 裁剪后的 TTL 秒, 作用域)。
func AutoContainGate(autonomy string, ass *model.AIAssessment, minConf float64, hardExcluded bool) (bool, string, int64, string) {
	if hardExcluded {
		return false, "命中硬排除清单（私网/白名单/控制台管理 IP/近期误报）", 0, ""
	}
	if autonomy == "" || autonomy == AutonomyLow {
		return false, "当前自主等级 low 不允许自动封禁", 0, ""
	}
	if ass == nil {
		return false, "缺少评估结论", 0, ""
	}
	if ass.Verdict != "malicious" {
		return false, "评估结论非 malicious（当前 " + ass.Verdict + "）", 0, ""
	}
	minConf = NormalizeAutoBlockMinConfidence(minConf)
	if ass.Confidence < minConf {
		return false, fmt.Sprintf("置信度 %.2f 低于阈值 %.2f", ass.Confidence, minConf), 0, ""
	}
	cat := strings.ToLower(strings.TrimSpace(ass.AttackType))
	if !autoBlockCategories[cat] {
		return false, "攻击类别 " + cat + " 不在自动封禁白名单", 0, ""
	}
	if strings.EqualFold(ass.FPRisk, "high") {
		return false, "误报风险 high", 0, ""
	}
	if !hasEvidence(ass.Evidence) {
		return false, "证据不足：评估未给出有效证据项", 0, ""
	}
	maxTTL := AutoBlockMaxTTL(autonomy)
	if maxTTL < 0 {
		return false, "当前自主等级不允许自动封禁", 0, ""
	}
	if maxTTL == 0 || maxTTL > 24*3600 {
		maxTTL = 24 * 3600 // 自动接管最长 24h，永久封禁必须人工确认
	}
	ttl := ass.BanTTLS
	if ttl < 60 {
		ttl = 3600
	}
	if ttl > maxTTL {
		ttl = maxTTL
	}
	return true, "", ttl, "site"
}

// hasEvidence 报告评估证据字段（JSON 数组）是否至少含一条非空证据项。
func hasEvidence(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "[]" {
		return false
	}
	var items []struct {
		Field   string `json:"field"`
		Snippet string `json:"snippet"`
		Why     string `json:"why"`
	}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return false
	}
	for _, it := range items {
		if strings.TrimSpace(it.Field) != "" || strings.TrimSpace(it.Snippet) != "" || strings.TrimSpace(it.Why) != "" {
			return true
		}
	}
	return false
}

// HardExcludedIP 报告 IP 是否命中硬排除：私网/回环/链路本地。
func HardExcludedIP(ip string) bool {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return true
	}
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast()
}

// InCIDRs 报告 IP 是否落在任一 CIDR/单 IP 内（控制台管理 IP 白名单）。
func InCIDRs(ip string, cidrs []string) bool {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(strings.TrimSpace(c)); err == nil {
			if p.Contains(a) {
				return true
			}
			continue
		}
		if b, err := netip.ParseAddr(strings.TrimSpace(c)); err == nil {
			if b.Unmap() == a {
				return true
			}
		}
	}
	return false
}

var _ = time.Now
