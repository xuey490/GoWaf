package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"gowaf/internal/store/model"
)

// newTestUpstreams 构造测试用 Upstreams。
func newTestUpstreams() *Upstreams { return NewUpstreams() }

// TestPassiveBreaker 网络层失败触发被动熔断：坏目标只盲试一次，随后被跳过。
func TestPassiveBreaker(t *testing.T) {
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer good.Close()
	gu, _ := url.Parse(good.URL)
	bu, _ := url.Parse("http://127.0.0.1:1") // 端口 1：连接必然被拒

	broken := &Target{URL: bu, Raw: bu.String(), Weight: 1, Priority: 1}
	broken.Healthy.Store(true)
	working := &Target{URL: gu, Raw: gu.String(), Weight: 1, Priority: 2}
	working.Healthy.Store(true)

	u := newTestUpstreams()
	ft := &failoverTransport{base: u.transport, h2base: u.h2Transport, targets: []*Target{broken, working}}

	req := httptest.NewRequest(http.MethodGet, "http://site.example/x", nil)
	req.Body = nil // httptest.NewRequest 会给空 body（NoBody），置 nil 模拟无 body 的可重放请求
	resp, err := ft.RoundTrip(req)
	if err != nil || resp == nil {
		t.Fatalf("应经 failover 成功: err=%v", err)
	}
	_ = resp.Body.Close()
	if broken.unhealthyUntil.Load() == 0 {
		t.Fatal("坏目标应被被动熔断")
	}
	if time.Now().UnixMilli() >= broken.unhealthyUntil.Load() {
		t.Fatal("熔断窗口应在未来")
	}

	// 第二次请求：坏目标被熔断跳过，仍成功
	req2 := httptest.NewRequest(http.MethodGet, "http://site.example/x", nil)
	req2.Body = nil
	resp2, err := ft.RoundTrip(req2)
	if err != nil || resp2 == nil {
		t.Fatalf("熔断后应仍成功: err=%v", err)
	}
	_ = resp2.Body.Close()
}

// TestTargetAvailableFailOpen 全部被熔断时 fail-open 回全部目标。
func TestTargetAvailableFailOpen(t *testing.T) {
	a := &Target{Weight: 1, Priority: 1}
	a.Healthy.Store(true)
	a.markUnhealthy()
	b := &Target{Weight: 1, Priority: 2}
	b.Healthy.Store(false)
	order := targetOrder([]*Target{a, b})
	if len(order) != 2 {
		t.Fatalf("全部不可用时应 fail-open 全量, got %d", len(order))
	}
}

// TestProbeTargetCustom 探测路径与状态码白名单。
func TestProbeTargetCustom(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	client := &http.Client{Timeout: 2 * time.Second}
	ctx := context.Background()

	// 默认：根路径 503 → 不健康
	tg := &Target{URL: u}
	if probeTarget(ctx, client, tg) {
		t.Fatal("根路径 503 应判不健康")
	}
	mu.Lock()
	if hits["/"] != 1 {
		mu.Unlock()
		t.Fatalf("默认探测应打根路径, hits=%v", hits)
	}
	mu.Unlock()

	// 自定义路径 → 200 → 健康
	tg2 := &Target{URL: u, ProbePath: "/healthz"}
	if !probeTarget(ctx, client, tg2) {
		t.Fatal("自定义路径 200 应判健康")
	}

	// 状态码白名单：根路径 503 命中 503 白名单
	tg3 := &Target{URL: u, ProbeCodes: []int{503}}
	if !probeTarget(ctx, client, tg3) {
		t.Fatal("503 命中白名单应判健康")
	}
	tg4 := &Target{URL: u, ProbeCodes: []int{200}}
	if probeTarget(ctx, client, tg4) {
		t.Fatal("503 不在白名单应判不健康")
	}
}

// TestParseProbeCodes 状态码解析。
func TestParseProbeCodes(t *testing.T) {
	if got := parseProbeCodes("200,204"); len(got) != 2 || got[0] != 200 || got[1] != 204 {
		t.Fatalf("解析不符: %v", got)
	}
	if got := parseProbeCodes("x,301"); len(got) != 1 || got[0] != 301 {
		t.Fatalf("非法项应忽略: %v", got)
	}
	if got := parseProbeCodes(""); got != nil {
		t.Fatalf("空应返回 nil: %v", got)
	}
}

// TestBuildRouterProbeMapping 模型字段 → Target 映射。
func TestBuildRouterProbeMapping(t *testing.T) {
	site := model.Site{
		Name: "demo", Hosts: `["demo.com"]`, Upstream: "http://127.0.0.1:9001", Enabled: 1,
	}
	site.ID = 7
	extra := map[uint][]model.SiteUpstream{
		7: {
			{SiteID: 7, Addr: "http://127.0.0.1:9002", Line: "bgp", Weight: 1, Priority: 2,
				Enabled: 1, ProbePath: "/healthz", ProbeCodes: "200,204", HTTP2: 1},
		},
	}
	r, err := BuildRouterWithUpstreams([]model.Site{site}, nil, extra)
	if err != nil {
		t.Fatalf("构建失败: %v", err)
	}
	route := r.Match("demo.com")
	if route == nil || len(route.Targets) < 2 {
		t.Fatalf("路由应含 2 目标: %+v", route)
	}
	last := route.Targets[len(route.Targets)-1]
	if last.ProbePath != "/healthz" || len(last.ProbeCodes) != 2 || !last.HTTP2 {
		t.Fatalf("探测字段映射不符: path=%q codes=%v h2=%v", last.ProbePath, last.ProbeCodes, last.HTTP2)
	}
}

// TestRenderBadGateway 自定义 502 模板渲染与转义。
func TestRenderBadGateway(t *testing.T) {
	SetBadGatewayTemplate("<p>{{status}}|{{site}}|{{reqid}}|{{reason}}</p>")
	t.Cleanup(func() { SetBadGatewayTemplate("") })
	req := httptest.NewRequest(http.MethodGet, "http://x.example/a", nil)
	req.Header.Set("X-Request-Id", "rid<1>")
	out := renderBadGateway(req, "demo&co")
	if !strings.Contains(out, "502|demo&amp;co|rid&lt;1&gt;|upstream_error") {
		t.Fatalf("渲染/转义不符: %s", out)
	}
	// 超长模板回退内置页
	SetBadGatewayTemplate(strings.Repeat("x", 4097))
	if !strings.Contains(renderBadGateway(req, "s"), "502 服务暂时不可用") {
		t.Fatal("超长模板应回退内置页")
	}
}
