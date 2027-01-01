package edge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gowaf/internal/config"
	"gowaf/internal/guard"
	"gowaf/internal/runtime"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// gatesHarness 构造带真实运行时（SQLite + 路由 + 限流器）的数据面处理器。
// 两个限流站点共用同一上游：观察站（observe + ipBurst 2）与防护站（protect +
// ipBurst 2），用于限流观察降级、等候室观察降级、WS 门禁三类回归。
// 返回 (*Handler, *runtime.Runtime, *store.Store)。
func gatesHarness(t *testing.T) (*Handler, *runtime.Runtime, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("upstream-ok"))
	}))
	t.Cleanup(upstream.Close)

	cfgYAML := "server:\n  listen: \"127.0.0.1:18997\"\n  admin_listen: \"127.0.0.1:18996\"\n" +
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
		{Name: "观察限流站", Hosts: `["observe-throttle.example.com"]`, Upstream: upstream.URL,
			Enabled: 1, DetectBody: 1, MaxBodyBytes: 262144,
			ProtectCfg: `{"enabled":1,"mode":"observe","blockScore":60,"challengeScore":30,"ipRps":1,"ipBurst":2}`},
		{Name: "防护限流站", Hosts: `["protect-throttle.example.com"]`, Upstream: upstream.URL,
			Enabled: 1, DetectBody: 1, MaxBodyBytes: 262144,
			ProtectCfg: `{"enabled":1,"mode":"protect","blockScore":60,"challengeScore":30,"ipRps":1,"ipBurst":2}`},
	}
	for i := range sites {
		if err := st.Gorm().Create(&sites[i]).Error; err != nil {
			t.Fatalf("写入站点失败: %v", err)
		}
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
	return New(rt), rt, st
}

// waitForEvent 轮询等待一条事件落库（EventWriter 每秒批量刷盘）。
// 参数 match：对事件的附加匹配 SQL 与参数（可为 nil）。
// 返回 model.Event：命中事件；超时直接 Fatal。
func waitForEvent(t *testing.T, st *store.Store, timeout time.Duration,
	extraSQL string, args ...any) model.Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var evs []model.Event
		q := st.Gorm()
		if extraSQL != "" {
			q = q.Where(extraSQL, args...)
		}
		if err := q.Order("id DESC").Limit(1).Find(&evs).Error; err == nil && len(evs) > 0 {
			return evs[0]
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("等待事件超时: %s %v", extraSQL, args)
	return model.Event{}
}

// TestObserveDowngradesRateLimit 观察模式限流回归：计数照记但动作降级为
// 放行 + log 事件；防护站同阈值仍 429。
func TestObserveDowngradesRateLimit(t *testing.T) {
	h, _, st := gatesHarness(t)
	const ip = "203.0.113.41"
	// 突发容量 2：第 3 个请求起触发限流
	for i := 0; i < 4; i++ {
		if w := doRequest(h, "observe-throttle.example.com", "/a", ip); w.Code != http.StatusOK {
			t.Fatalf("观察站限流命中后应放行（第 %d 个请求），实际 %d body=%s", i+1, w.Code, w.Body.String())
		}
	}
	const ip2 = "203.0.113.42"
	w := doRequest(h, "protect-throttle.example.com", "/a", ip2)
	if w.Code != http.StatusOK {
		t.Fatalf("防护站前 2 个请求应放行，实际 %d", w.Code)
	}
	w = doRequest(h, "protect-throttle.example.com", "/a", ip2)
	if w.Code != http.StatusOK {
		t.Fatalf("防护站第 2 个请求应放行，实际 %d", w.Code)
	}
	w = doRequest(h, "protect-throttle.example.com", "/a", ip2)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("防护站第 3 个请求应 429，实际 %d body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("X-WAF-Reason"); got != string(guard.ReasonRate) {
		t.Fatalf("拦截原因应为 rate，实际 %q", got)
	}
	ev := waitForEvent(t, st, 4*time.Second, "site = ? AND action = ?", "观察限流站", "log")
	if !strings.Contains(ev.Categories, "rate_limited") {
		t.Fatalf("观察降级事件应带 rate_limited 归因: %+v", ev)
	}
	if !strings.Contains(ev.RuleIDs, "rate") {
		t.Fatalf("事件应保留限流原因(RuleIDs JSON 内含 rate): %+v", ev)
	}
}

// TestObserveWaitRoomSkipsQueue 观察模式等候室回归：不排队直接放行，
// 满员时事件降级为 log；防护站满员仍 429 + Retry-After。
func TestObserveWaitRoomSkipsQueue(t *testing.T) {
	h, rt, st := gatesHarness(t)
	upsertSetting(t, st, rt, runtime.KeyWaitEnabled, "true")
	upsertSetting(t, st, rt, runtime.KeyWaitMax, "1")
	upsertSetting(t, st, rt, runtime.KeyWaitTimeout, "50")
	wr := rt.WaitRoom.Load()
	if wr == nil {
		t.Fatal("等候室未启用")
	}
	if !wr.Acquire(0) {
		t.Fatal("占位槽位失败")
	}
	if w := doRequest(h, "observe-throttle.example.com", "/queue", "203.0.113.51"); w.Code != http.StatusOK {
		t.Fatalf("观察站满员时应直接放行，实际 %d", w.Code)
	}
	w := doRequest(h, "protect-throttle.example.com", "/queue", "203.0.113.52")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("防护站满员时应 429，实际 %d", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got == "" {
		t.Fatal("429 应带 Retry-After")
	}
	wr.Release()
	ev := waitForEvent(t, st, 4*time.Second, "site = ? AND action = ?", "观察限流站", "log")
	if !strings.Contains(ev.Categories, "waitroom") {
		t.Fatalf("满员观察事件应带 waitroom 归因: %+v", ev)
	}
}

// TestWSRequirePassGate WS 升级门禁：全局设置开启即拦，已持证人机校验
// 通行证者放行；非 WS 请求不受影响；设置关闭时不拦。
func TestWSRequirePassGate(t *testing.T) {
	h, rt, st := gatesHarness(t)
	const ip = "203.0.113.61"
	const host = "observe-throttle.example.com"
	wsReq := func(passCookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+"/ws", nil)
		req.RemoteAddr = ip + ":51000"
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Connection", "Upgrade")
		if passCookie != "" {
			req.AddCookie(&http.Cookie{Name: rt.Chall.CookieName(), Value: passCookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	// 设置关闭：默认不拦
	if w := wsReq(""); w.Code != http.StatusOK {
		t.Fatalf("设置关闭时 WS 请求应放行，实际 %d", w.Code)
	}

	upsertSetting(t, st, rt, runtime.KeyWSRequirePass, "true")
	if w := wsReq(""); w.Code != http.StatusForbidden {
		t.Fatalf("设置开启且无通行证应 403，实际 %d", w.Code)
	}
	w := wsReq("")
	if got := w.Header().Get("X-WAF-Reason"); got != "ws_pass_required" {
		t.Fatalf("拦截原因应为 ws_pass_required，实际 %q", got)
	}

	token := rt.Chall.Sign(ip, time.Now())
	if w := wsReq(token); w.Code != http.StatusOK {
		t.Fatalf("已持证人机校验通行证应放行，实际 %d body=%s", w.Code, w.Body.String())
	}

	// 非 WS 请求不受门禁影响
	if w := doRequest(h, host, "/plain", ip); w.Code != http.StatusOK {
		t.Fatalf("非 WS 请求应放行，实际 %d", w.Code)
	}
}

// TestJA4Decision JA4 处置纯函数：规则动作优先，非法动作回退既有黑名单。
func TestJA4Decision(t *testing.T) {
	cases := []struct {
		name          string
		rule          model.Ja4Rule
		ruleOK        bool
		legacyBlocked bool
		want          string
	}{
		{name: "规则拦截", rule: model.Ja4Rule{Action: "block"}, ruleOK: true, want: "block"},
		{name: "规则放行", rule: model.Ja4Rule{Action: "allow"}, ruleOK: true, want: "allow"},
		{name: "规则观察", rule: model.Ja4Rule{Action: "observe"}, ruleOK: true, want: "observe"},
		{name: "规则命中且黑名单也命中以规则为准", rule: model.Ja4Rule{Action: "allow"}, ruleOK: true, legacyBlocked: true, want: "allow"},
		{name: "非法动作回退黑名单", rule: model.Ja4Rule{Action: "watch"}, ruleOK: true, legacyBlocked: true, want: "block"},
		{name: "未命中规则走黑名单", ruleOK: false, legacyBlocked: true, want: "block"},
		{name: "全不命中无处置", ruleOK: false, want: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ja4Decision(c.rule, c.ruleOK, c.legacyBlocked); got != c.want {
				t.Fatalf("ja4Decision = %q, want %q", got, c.want)
			}
		})
	}
}

// TestIsWebSocketUpgrade 升级头识别。
func TestIsWebSocketUpgrade(t *testing.T) {
	for _, h := range []string{"websocket", "WebSocket", "  websocket  "} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Upgrade", h)
		if !isWebSocketUpgrade(r) {
			t.Fatalf("Upgrade=%q 应识别为 WS 升级", h)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if isWebSocketUpgrade(r) {
		t.Fatal("无 Upgrade 头不应命中")
	}
	r.Header.Set("Upgrade", "h2c")
	if isWebSocketUpgrade(r) {
		t.Fatal("h2c 不应命中")
	}
}
