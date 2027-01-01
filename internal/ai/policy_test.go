package ai

import (
	"encoding/json"
	"testing"

	"gowaf/internal/store/model"
	"gowaf/internal/waftools"
)

// decideRows 自主等级 × 风险决策表。
func TestDecideMatrix(t *testing.T) {
	banArgs := func(ttl int64, scope string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"ttl": ttl, "scope": scope})
		return b
	}
	cases := []struct {
		auto, risk, tool string
		args             json.RawMessage
		want             Decision
	}{
		{AutonomyLow, waftools.RiskLow, "waf_events", nil, DecideExecuted},
		{AutonomyLow, waftools.RiskMedium, "waf_ban_ip", banArgs(600, "site"), DecideDeferred},
		{AutonomyLow, waftools.RiskCritical, "waf_settings_update", nil, DecideDeferred},
		{AutonomyMedium, waftools.RiskMedium, "waf_unban_ip", nil, DecideExecuted},
		{AutonomyMedium, waftools.RiskMedium, "waf_ban_ip", banArgs(600, "site"), DecideExecuted},
		{AutonomyMedium, waftools.RiskMedium, "waf_ban_ip", banArgs(7200, "site"), DecideDeferred},
		{AutonomyMedium, waftools.RiskMedium, "waf_ban_ip", banArgs(0, "site"), DecideDeferred},
		{AutonomyMedium, waftools.RiskHigh, "ai_proposal_apply", nil, DecideDeferred},
		{AutonomyHigh, waftools.RiskHigh, "ai_proposal_apply", nil, DecideExecuted},
		{AutonomyHigh, waftools.RiskMedium, "waf_ban_ip", banArgs(86400, "site"), DecideExecuted},
		{AutonomyHigh, waftools.RiskMedium, "waf_ban_ip", banArgs(0, "site"), DecideDeferred},
		{AutonomyGod, waftools.RiskHigh, "ai_proposal_rollback", nil, DecideExecuted},
		{AutonomyGod, waftools.RiskMedium, "waf_ban_ip", banArgs(0, "global"), DecideExecuted},
		{AutonomyGod, waftools.RiskCritical, "waf_settings_update", nil, DecideDeferred},
	}
	for _, c := range cases {
		if got := Decide(c.auto, c.risk, c.tool, c.args); got != c.want {
			t.Fatalf("Decide(%s,%s,%s)=%v want=%v", c.auto, c.risk, c.tool, got, c.want)
		}
	}
}

func TestAutoBlockGate(t *testing.T) {
	ass := func(verdict string, conf float64, cat, fp string, ttl int64) *model.AIAssessment {
		return &model.AIAssessment{Verdict: verdict, Confidence: conf, AttackType: cat, FPRisk: fp, BanTTLS: ttl}
	}
	if ok, _, _, _ := AutoBlockGate(AutonomyLow, ass("malicious", 0.99, "scanner", "low", 3600), false); ok {
		t.Fatal("low 等级不允许自动封禁")
	}
	if ok, _, _, _ := AutoBlockGate(AutonomyMedium, ass("benign", 0.99, "scanner", "low", 3600), false); ok {
		t.Fatal("非 malicious 不允许")
	}
	if ok, _, _, _ := AutoBlockGate(AutonomyMedium, ass("malicious", 0.5, "scanner", "low", 3600), false); ok {
		t.Fatal("置信度不足")
	}
	if ok, _, _, _ := AutoBlockGate(AutonomyMedium, ass("malicious", 0.95, "unknown", "low", 3600), false); ok {
		t.Fatal("unknown 类别不在白名单")
	}
	ok, _, ttl, scope := AutoBlockGate(AutonomyMedium, ass("malicious", 0.95, "scanner", "low", 7200), false)
	if !ok || ttl != 3600 || scope != "site" {
		t.Fatalf("medium 裁剪: ok=%v ttl=%d scope=%s", ok, ttl, scope)
	}
	ok, _, ttl, scope = AutoBlockGate(AutonomyGod, ass("malicious", 0.8, "scanner", "low", 0), false)
	if !ok || ttl != 3600 || scope != "global" {
		t.Fatalf("god scanner 全局: ok=%v ttl=%d scope=%s", ok, ttl, scope)
	}
	if ok, _, _, _ := AutoBlockGate(AutonomyGod, ass("malicious", 0.9, "rce", "low", 3600), true); ok {
		t.Fatal("硬排除命中必须拒绝")
	}
}

func TestHardExcludedIP(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.1", "169.254.1.1", "not-an-ip"} {
		if !HardExcludedIP(ip) {
			t.Fatalf("%s 应硬排除", ip)
		}
	}
	if HardExcludedIP("8.8.8.8") {
		t.Fatal("公网 IP 不应排除")
	}
}

func TestBudget(t *testing.T) {
	b := NewBudget(100, 2, 1)
	if !b.AllowTokens() {
		t.Fatal("初始应允许")
	}
	b.AddTokens(60, 50) // 110 > 100
	if b.AllowTokens() {
		t.Fatal("超预算应拒绝")
	}
	if !b.AllowBan() {
		t.Fatal("第一个封禁应允许")
	}
	b.AddBan()
	if b.AllowBan() {
		t.Fatal("小时上限 1 已达")
	}
}

func TestValidateRuleDef(t *testing.T) {
	good := ruleDef{ID: "ai-sqli-tautology", Name: "SQL 恒真探测", Category: "sqli",
		Score: 45, Targets: []string{"query", "body"}, Keywords: []string{"or"},
		Pattern: `\b(or|and)\b\s+['\"]?\d+['\"]?\s*=\s*['\"]?\d+`, Action: "log"}
	if err := validateRuleDef(good); err != nil {
		t.Fatalf("合法规则被拒: %v", err)
	}
	bad := []ruleDef{
		{ID: "bad-id", Name: "x", Category: "sqli", Score: 30, Targets: []string{"query"}, Keywords: []string{"a"}, Pattern: ".", Action: "log"},
		{ID: "ai-sqli-x", Name: "x", Category: "sqli", Score: 0, Targets: []string{"query"}, Keywords: []string{"a"}, Pattern: ".", Action: "log"},
		{ID: "ai-sqli-x", Name: "x", Category: "sqli", Score: 30, Targets: []string{"query"}, Keywords: nil, Pattern: ".", Action: "log"},
		{ID: "ai-sqli-x", Name: "x", Category: "sqli", Score: 30, Targets: []string{"query"}, Keywords: []string{"a"}, Pattern: "(", Action: "log"},
		{ID: "ai-sqli-x", Name: "x", Category: "sqli", Score: 30, Targets: []string{"query"}, Keywords: []string{"a"}, Pattern: ".", Action: "ban"},
	}
	for i, b := range bad {
		if err := validateRuleDef(b); err == nil {
			t.Fatalf("bad[%d] 应拒绝", i)
		}
	}
}

func TestAutoContainGate(t *testing.T) {
	ev := `[{"field":"query","snippet":"id=1' or '1'='1","why":"SQL 注入恒真"}]`
	ass := func(verdict string, conf float64, cat, fp string, ttl int64, evidence string) *model.AIAssessment {
		return &model.AIAssessment{Verdict: verdict, Confidence: conf, AttackType: cat, FPRisk: fp, BanTTLS: ttl, Evidence: evidence}
	}
	// low 自主等级：永不自动封禁
	if ok, _, _, _ := AutoContainGate(AutonomyLow, ass("malicious", 0.99, "sqli", "low", 3600, ev), 0.6, false); ok {
		t.Fatal("low 等级不允许自动封禁")
	}
	// 置信度阈值可配置：0.6 阈值下 0.65 放行，0.9 阈值下同评估拒绝
	if ok, _, ttl, scope := AutoContainGate(AutonomyGod, ass("malicious", 0.65, "sqli", "low", 7200, ev), 0.6, false); !ok || ttl != 7200 || scope != "site" {
		t.Fatalf("阈值 0.6 应放行: ok=%v ttl=%d scope=%s", ok, ttl, scope)
	}
	if ok, _, _, _ := AutoContainGate(AutonomyGod, ass("malicious", 0.65, "sqli", "low", 7200, ev), 0.9, false); ok {
		t.Fatal("阈值 0.9 应拒绝 0.65")
	}
	// 非 malicious / 类别不在白名单 / 误报风险 high / 证据为空：一律拒绝
	if ok, _, _, _ := AutoContainGate(AutonomyGod, ass("suspicious", 0.99, "sqli", "low", 3600, ev), 0.6, false); ok {
		t.Fatal("非 malicious 不允许")
	}
	if ok, _, _, _ := AutoContainGate(AutonomyGod, ass("malicious", 0.99, "unknown", "low", 3600, ev), 0.6, false); ok {
		t.Fatal("unknown 类别不允许")
	}
	if ok, _, _, _ := AutoContainGate(AutonomyGod, ass("malicious", 0.99, "sqli", "high", 3600, ev), 0.6, false); ok {
		t.Fatal("误报风险 high 不允许")
	}
	if ok, _, _, _ := AutoContainGate(AutonomyGod, ass("malicious", 0.99, "sqli", "low", 3600, "[]"), 0.6, false); ok {
		t.Fatal("证据为空不允许")
	}
	if ok, _, _, _ := AutoContainGate(AutonomyGod, ass("malicious", 0.99, "sqli", "low", 3600, "not-json"), 0.6, false); ok {
		t.Fatal("证据非法不允许")
	}
	if ok, _, _, _ := AutoContainGate(AutonomyGod, ass("malicious", 0.99, "sqli", "low", 3600, ev), 0.6, true); ok {
		t.Fatal("硬排除命中必须拒绝")
	}
	// TTL 约束：永不超过自主等级上限，且 god 也绝不永久/超过 24h
	ok, _, ttl, _ := AutoContainGate(AutonomyMedium, ass("malicious", 0.95, "sqli", "low", 7200, ev), 0.6, false)
	if !ok || ttl != 3600 {
		t.Fatalf("medium 应裁剪到 1h: ok=%v ttl=%d", ok, ttl)
	}
	ok, _, ttl, _ = AutoContainGate(AutonomyGod, ass("malicious", 0.95, "sqli", "low", 0, ev), 0.6, false)
	if !ok || ttl != 3600 {
		t.Fatalf("ttl=0 应兜底 1h（不自动永久）: ok=%v ttl=%d", ok, ttl)
	}
	ok, _, ttl, _ = AutoContainGate(AutonomyGod, ass("malicious", 0.95, "sqli", "low", 30*24*3600, ev), 0.6, false)
	if !ok || ttl != 24*3600 {
		t.Fatalf("god 自动封禁最长 24h: ok=%v ttl=%d", ok, ttl)
	}
}

func TestNormalizeAutoBlockMinConfidence(t *testing.T) {
	if got := NormalizeAutoBlockMinConfidence(0); got != DefaultAutoBlockMinConfidence {
		t.Fatalf("非法值应回退默认: %v", got)
	}
	if got := NormalizeAutoBlockMinConfidence(0.2); got != DefaultAutoBlockMinConfidence {
		t.Fatalf("低于 0.5 应回退默认: %v", got)
	}
	if got := NormalizeAutoBlockMinConfidence(1.5); got != 1 {
		t.Fatalf("超过 1 应夹到 1: %v", got)
	}
	if got := NormalizeAutoBlockMinConfidence(0.75); got != 0.75 {
		t.Fatalf("合法值应保留: %v", got)
	}
}
