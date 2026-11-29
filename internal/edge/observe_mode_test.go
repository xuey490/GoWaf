package edge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gowaf/internal/config"
	"gowaf/internal/proxy"
	"gowaf/internal/runtime"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// TestEffectiveObserve 验证观察模式的判定：站点显式设置的模式优先，
// 未设置（空串）才跟随全局；两个方向都要能表达。
func TestEffectiveObserve(t *testing.T) {
	cases := []struct {
		name     string
		global   string
		guard    *proxy.SiteGuard
		expected bool
	}{
		{name: "全局观察", global: "observe", guard: nil, expected: true},
		{name: "全局观察下站点显式保护", global: "observe", guard: &proxy.SiteGuard{Mode: "protect"}, expected: false},
		{name: "站点未设置模式时跟随全局观察", global: "observe", guard: &proxy.SiteGuard{Mode: ""}, expected: true},
		{name: "站点观察", global: "protect", guard: &proxy.SiteGuard{Mode: "observe"}, expected: true},
		{name: "站点防护", global: "protect", guard: &proxy.SiteGuard{Mode: "protect"}, expected: false},
		{name: "站点跟随全局", global: "protect", guard: &proxy.SiteGuard{Mode: ""}, expected: false},
		{name: "无站点覆盖", global: "protect", guard: nil, expected: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := effectiveObserve(c.global, c.guard); got != c.expected {
				t.Fatalf("effectiveObserve(%q, %+v) = %v, want %v", c.global, c.guard, got, c.expected)
			}
		})
	}
}

// TestResolveActionSiteObserveDowngradesBan 是本次缺陷的直接回归：
// action=ban 由引擎在全局 protect 下打好标记，旧实现先判 ban 直接短路，
// 站点级观察模式对「命中即封」规则完全无效。修复后必须降级为 log。
func TestResolveActionSiteObserveDowngradesBan(t *testing.T) {
	observe := &proxy.SiteGuard{Mode: "observe", BlockScore: 60, ChallengeScore: 30}
	if got := resolveAction("ban", 10, observe, "protect", 60, 30); got != "log" {
		t.Fatalf("站点观察模式下 action=ban 应降级为 log，实际 %q", got)
	}
	// 未命中任何规则时保持 pass，避免把正常请求记成 log 污染事件
	if got := resolveAction("", 0, observe, "protect", 60, 30); got != "pass" {
		t.Fatalf("无命中应为 pass，实际 %q", got)
	}
	// 站点防护模式仍按原语义一次即封
	if got := resolveAction("ban", 10, &proxy.SiteGuard{Mode: "protect"}, "protect", 60, 30); got != "ban" {
		t.Fatalf("站点防护模式下 action=ban 应保持 ban，实际 %q", got)
	}
}

// TestResolveActionKeepsThresholds 验证阈值重判未被观察模式改造影响：
// 超过 blockScore 拦、超过 challengeScore 挑战、其余记录；站点阈值优先于全局。
func TestResolveActionKeepsThresholds(t *testing.T) {
	guard := &proxy.SiteGuard{Mode: "protect", BlockScore: 100, ChallengeScore: 40}
	cases := []struct {
		score    int
		expected string
	}{
		{score: 0, expected: "pass"},
		{score: 39, expected: "log"},
		{score: 40, expected: "challenge"},
		{score: 99, expected: "challenge"},
		{score: 100, expected: "block"},
	}
	for _, c := range cases {
		if got := resolveAction("", c.score, guard, "protect", 60, 30); got != c.expected {
			t.Fatalf("score=%d 动作 = %q, want %q", c.score, got, c.expected)
		}
	}
	// guard 为 nil 时走全局阈值
	if got := resolveAction("", 60, nil, "protect", 60, 30); got != "block" {
		t.Fatalf("全局阈值 60 分应拦截，实际 %q", got)
	}
}

// observeHarness 构造带真实运行时（SQLite + 路由 + 封禁表）的数据面处理器。
// 两个站点共用同一个上游：observe.example.com 为站点级观察，protect.example.com 为防护。
// 返回 *Handler：可直接分发请求的处理器；返回 *runtime.Runtime：供用例写封禁。
func observeHarness(t *testing.T) (*Handler, *runtime.Runtime, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("upstream-ok"))
	}))
	t.Cleanup(upstream.Close)

	cfgYAML := "server:\n  listen: \"127.0.0.1:18999\"\n  admin_listen: \"127.0.0.1:18998\"\n" +
		"engine:\n  mode: protect\n  block_score: 60\n  challenge_score: 30\n" +
		"storage:\n  dsn: \"" + filepath.ToSlash(filepath.Join(dir, "waf.db")) + "\"\n" +
		"admin:\n  jwt_secret_file: \"" + filepath.ToSlash(filepath.Join(dir, "jwt.key")) + "\"\n"
	cfgPath := filepath.Join(dir, "cfg.yaml")
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("配置加载失败: %v", err)
	}
	st, err := store.Open(filepath.Join(dir, "waf.db"))
	if err != nil {
		t.Fatalf("存储打开失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sites := []model.Site{
		{Name: "观察站", Hosts: `["observe.example.com"]`, Upstream: upstream.URL,
			Enabled: 1, DetectBody: 1, MaxBodyBytes: 262144,
			ProtectCfg: `{"enabled":1,"mode":"observe","blockScore":60,"challengeScore":30}`},
		{Name: "防护站", Hosts: `["protect.example.com"]`, Upstream: upstream.URL,
			Enabled: 1, DetectBody: 1, MaxBodyBytes: 262144,
			ProtectCfg: `{"enabled":1,"mode":"protect","blockScore":60,"challengeScore":30}`},
	}
	for i := range sites {
		if err := st.Gorm().Create(&sites[i]).Error; err != nil {
			t.Fatalf("写入站点失败: %v", err)
		}
	}
	// action=ban 的高危规则：全局 protect 下引擎会直接把动作打成 ban
	rule := model.Rule{
		ID: "test-ban-path", Name: "测试-命中即封", Category: "test", Score: 10,
		Targets: "path", Keywords: `["/blockme"]`, Pattern: "/blockme",
		Action: "ban", Enabled: 1, Priority: 100,
	}
	if err := st.Gorm().Create(&rule).Error; err != nil {
		t.Fatalf("写入规则失败: %v", err)
	}

	rt, err := runtime.New(cfg, st, nil, "test")
	if err != nil {
		t.Fatalf("runtime 初始化失败: %v", err)
	}
	rt.Events = st.NewEventWriter(0, 0, 0)
	t.Cleanup(rt.Events.Close)
	if err := rt.Reload(context.Background()); err != nil {
		t.Fatalf("runtime reload 失败: %v", err)
	}
	// 测试数据自检：站点级观察必须真正解析成 Guard，否则用例会退化成「跟随全局」
	route := rt.Router().Match("observe.example.com")
	if route == nil || route.Guard == nil || route.Guard.Mode != "observe" {
		t.Fatalf("观察站站点防护未生效: route=%+v", route)
	}
	return New(rt), rt, st
}

// doRequest 以指定源 IP 访问指定 Host，返回响应记录器。
func doRequest(h *Handler, host, path, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
	req.RemoteAddr = ip + ":43210"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// TestSiteObserveSkipsExistingBan 复现线上现象：IP 已在封禁表时，
// 站点切到观察模式后旧实现仍返回 403（因为封禁闸门只认全局模式）。
func TestSiteObserveSkipsExistingBan(t *testing.T) {
	h, rt, _ := observeHarness(t)
	const ip = "203.0.113.9"
	rt.Bans.Ban(ip, "", 0) // 全局永久封禁，模拟一次误报留下的记录

	if w := doRequest(h, "observe.example.com", "/hello", ip); w.Code != http.StatusOK {
		t.Fatalf("站点观察模式应放行已封禁 IP，实际 %d（body=%s）", w.Code, w.Body.String())
	}
	w := doRequest(h, "protect.example.com", "/hello", ip)
	if w.Code != http.StatusForbidden {
		t.Fatalf("防护站点仍应拦截已封禁 IP，实际 %d", w.Code)
	}
	if got := w.Header().Get("X-WAF-Reason"); got != "ip_banned" {
		t.Fatalf("拦截原因应为 ip_banned，实际 %q", got)
	}
}

// TestSiteObserveDowngradesBanRule 验证站点观察模式下 action=ban 规则只记录：
// 同一 IP 同一路径，观察站放行且不写封禁，防护站 403 并落 rule_ban 记录。
func TestSiteObserveDowngradesBanRule(t *testing.T) {
	h, _, st := observeHarness(t)
	const observeIP = "203.0.113.21"
	const protectIP = "203.0.113.22"

	if w := doRequest(h, "observe.example.com", "/blockme", observeIP); w.Code != http.StatusOK {
		t.Fatalf("站点观察模式下高危规则不应拦截，实际 %d（body=%s）", w.Code, w.Body.String())
	}
	var cnt int64
	if err := st.Gorm().Model(&model.Ban{}).Where("ip = ?", observeIP).Count(&cnt).Error; err != nil {
		t.Fatalf("查询封禁失败: %v", err)
	}
	if cnt != 0 {
		t.Fatalf("观察模式不应写封禁记录，实际 %d 条", cnt)
	}

	w := doRequest(h, "protect.example.com", "/blockme", protectIP)
	if w.Code != http.StatusForbidden {
		t.Fatalf("防护站点应拦截 action=ban 规则，实际 %d", w.Code)
	}
	if got := w.Header().Get("X-WAF-Action"); got != "ban" {
		t.Fatalf("防护站点处置动作应为 ban，实际 %q", got)
	}
	if err := st.Gorm().Model(&model.Ban{}).Where("ip = ?", protectIP).Count(&cnt).Error; err != nil {
		t.Fatalf("查询封禁失败: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("防护站点应写 1 条封禁记录，实际 %d 条", cnt)
	}
}
