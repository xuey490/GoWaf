package edge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gowaf/internal/config"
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
