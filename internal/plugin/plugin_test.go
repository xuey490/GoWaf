package plugin

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"gowaf/internal/store"
	"gowaf/internal/store/model"
	"gowaf/plugins"
)

// TestSandboxBlocksDangerous 验证沙箱移除了文件/加载/系统类能力。
func TestSandboxBlocksDangerous(t *testing.T) {
	cases := []string{
		`os.execute("echo hi")`,
		`io.open("/etc/passwd")`,
		`require("os")`,
		`dofile("/etc/passwd")`,
		`loadfile("/etc/passwd")`,
		`loadstring("return 1")()`,
		`collectgarbage()`,
	}
	for _, script := range cases {
		_, err := RunOnce(context.Background(), script, "log", "", 300, model.Event{})
		if err == nil {
			t.Errorf("沙箱未拦截危险能力: %s", script)
		}
	}
}

// TestTimeout 验证死循环会被超时中断（不拖死工作协程）。
func TestTimeout(t *testing.T) {
	start := time.Now()
	_, err := RunOnce(context.Background(), `while true do end`, "log", "", 80, model.Event{})
	if err == nil {
		t.Fatal("死循环未超时")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("超时未生效，耗时 %v", d)
	}
}

// TestPermissionDenied 验证未授予 ban 权限时脚本调用被拒绝。
func TestPermissionDenied(t *testing.T) {
	logs, err := RunOnce(context.Background(),
		`local ok, err = waf.ban("203.0.113.9", 60, "test"); waf.log("info", tostring(ok) .. "|" .. tostring(err))`,
		"log", "", 300, model.Event{})
	if err != nil {
		t.Fatalf("脚本执行失败: %v", err)
	}
	if len(logs) != 1 || !strings.Contains(logs[0].Message, "false|permission denied") {
		t.Fatalf("权限拒绝日志不符: %+v", logs)
	}
}

// TestKVAndEvent 验证 event 字段与 KV 计数 API。
func TestKVAndEvent(t *testing.T) {
	script := `
waf.log("info", event.client_ip .. "|" .. event.action .. "|" .. #event.categories)
local n = waf.kv_incr("k", 60)
waf.log("info", "n=" .. tostring(n))
`
	ev := model.Event{ClientIP: "203.0.113.5", Action: "block", Categories: `["sqli","xss"]`}
	logs, err := RunOnce(context.Background(), script, "log", "", 300, ev)
	if err != nil {
		t.Fatalf("执行失败: %v", err)
	}
	if len(logs) != 2 || logs[0].Message != "203.0.113.5|block|2" || logs[1].Message != "n=1" {
		t.Fatalf("日志不符: %+v", logs)
	}
}

// TestHostAllowlist 验证 http 主机白名单与私网拦截。
func TestHostAllowlist(t *testing.T) {
	if !hostAllowed("hooks.example.com", []string{"hooks.example.com"}) {
		t.Fatal("精确匹配失败")
	}
	if !hostAllowed("a.example.com", []string{"*.example.com"}) || !hostAllowed("example.com", []string{"*.example.com"}) {
		t.Fatal("通配匹配失败")
	}
	if hostAllowed("evil.com", []string{"*.example.com"}) {
		t.Fatal("跨域误放行")
	}
	// 私网/回环/链路本地/元数据地址必须被拦截
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "::1", "fc00::1", "100.64.0.1", "0.0.0.0"} {
		if !blockedIP(net.ParseIP(s)) {
			t.Errorf("私网地址未拦截: %s", s)
		}
	}
	if blockedIP(net.ParseIP("93.184.216.34")) {
		t.Fatal("公网地址被误拦")
	}
	// 不在白名单 → 直接拒绝（不发起网络请求）
	if _, _, err := doHTTP("GET", "https://evil.tld/x", "", nil, []string{"hooks.example.com"}); err == nil {
		t.Fatal("白名单外主机未拒绝")
	}
}

// TestExamplesCompile 验证内嵌示例脚本全部通过语法校验。
func TestExamplesCompile(t *testing.T) {
	entries, err := plugins.FS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".lua") {
			continue
		}
		b, _ := plugins.FS.ReadFile(e.Name())
		if err := ValidateScript(string(b)); err != nil {
			t.Errorf("示例 %s 语法错误: %v", e.Name(), err)
		}
		n++
	}
	if n < 3 {
		t.Fatalf("示例插件不足 3 个: %d", n)
	}
}

// TestManagerPipeline 验证完整链路：Reload → Offer → 执行 → 封禁回调 → 统计。
func TestManagerPipeline(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/plugin.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := SeedExamples(st); err != nil {
		t.Fatal(err)
	}
	var seeded int64
	st.Gorm().Model(&model.Plugin{}).Count(&seeded)
	if seeded < 3 {
		t.Fatalf("示例未写入: %d", seeded)
	}
	// 启用 auto-ban-scanner 并把阈值脚本改为 2 次命中即封（加快测试）
	var row model.Plugin
	if err := st.Gorm().Where("name = ?", "auto-ban-scanner").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	row.Enabled = 1
	row.Script = `
if event.score < 60 then return end
local n = waf.kv_incr("t:" .. event.client_ip, 60)
if n >= 2 then waf.ban(event.client_ip, 120, "test-ban") end
`
	if err := st.Gorm().Save(&row).Error; err != nil {
		t.Fatal(err)
	}

	type banCall struct {
		ip, site, reason string
		ttl              int64
	}
	bans := make(chan banCall, 4)
	m := New(st, Deps{Ban: func(ip, site, reason string, ttlSec int64) error {
		bans <- banCall{ip, site, reason, ttlSec}
		return nil
	}})
	m.Start()
	defer m.Stop()
	if err := m.Reload(); err != nil {
		t.Fatal(err)
	}
	if m.EnabledCount() != 1 {
		t.Fatalf("启用数不符: %d", m.EnabledCount())
	}
	ev := model.Event{ClientIP: "203.0.113.77", Site: "demo", Action: "block", Score: 80}
	m.Offer(ev)
	m.Offer(ev)
	select {
	case b := <-bans:
		if b.ip != "203.0.113.77" || b.ttl != 120 || b.reason != "test-ban" {
			t.Fatalf("封禁回调参数不符: %+v", b)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("插件未触发封禁")
	}
	// 统计最终一致：Runs>=2
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := m.Stats(row.ID); st.Runs >= 2 {
			if st.Bans != 1 {
				t.Fatalf("ban 统计不符: %+v", st)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("统计未更新: %+v", m.Stats(row.ID))
}
