package acme

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newRenewTestManager 建带独立 StateDir 的管理器（LoadConf 返回未配置目录）。
func newRenewTestManager(t *testing.T, conf Conf) *Manager {
	t.Helper()
	m := New(Options{
		StateDir: t.TempDir(),
		CertDir:  filepath.Join(t.TempDir(), "certs"),
		LoadConf: func() Conf { return conf },
	})
	return m
}

// TestMarkIssuedMarker 标记写入与跨实例可读。
func TestMarkIssuedMarker(t *testing.T) {
	stateDir := t.TempDir()
	m := New(Options{StateDir: stateDir})
	m.markIssued([]string{"Example.COM", "api.example.com"})

	if !m.isIssued("example.com") || !m.isIssued("api.example.com") {
		t.Fatal("标记后应可查到（大小写归一）")
	}
	if _, err := os.Stat(filepath.Join(stateDir, issuedFile)); err != nil {
		t.Fatalf("标记文件不存在: %v", err)
	}

	// 新实例（模拟重启）仍可读
	m2 := New(Options{StateDir: stateDir})
	if !m2.isIssued("EXAMPLE.com") {
		t.Fatal("重启后标记应可读")
	}

	// 未标记域名
	if m2.isIssued("other.example.com") {
		t.Fatal("未标记域名不应命中")
	}
}

// TestRenewDueFiltering 续期筛选：未到期跳过 / 无配置 / 泛域名 / 无标记 各归其位。
func TestRenewDueFiltering(t *testing.T) {
	m := newRenewTestManager(t, Conf{}) // Directory 为空 = 未配置
	m.markIssued([]string{"a.example.com"})

	future := time.Now().AddDate(0, 0, 90)
	soon := time.Now().AddDate(0, 0, 10)

	// 场景 A：未配置 ACME → 全部到期的证书归「未配置」
	rep, err := m.RenewDue(nil, RenewOptions{RenewDays: 30, Certs: []CertRef{
		{Domains: []string{"not-due.example.com"}, NotAfter: future},
		{Domains: []string{"a.example.com"}, NotAfter: soon},
		{Domains: []string{"*.wild.example.com"}, NotAfter: soon},
		{Domains: []string{"unmarked.example.com"}, NotAfter: soon},
	}})
	if err != nil {
		t.Fatalf("RenewDue 不应返回错误: %v", err)
	}

	if len(rep.Renewed) != 0 || len(rep.Failed) != 0 {
		t.Fatalf("无配置时不应有续期/失败: %+v", rep)
	}
	if len(rep.ExpiringSoon) != 3 {
		t.Fatalf("ExpiringSoon 应 3 项(未到期跳过), got %d: %+v", len(rep.ExpiringSoon), rep.ExpiringSoon)
	}
	if !strings.Contains(strings.Join(rep.ExpiringSoon, "|"), "未配置 ACME") {
		t.Fatalf("原因标注不符: %+v", rep.ExpiringSoon)
	}
}

// TestRenewDueConfiguredBranches 已配置 ACME 时：泛域名/无标记分别归位。
func TestRenewDueConfiguredBranches(t *testing.T) {
	m := newRenewTestManager(t, Conf{Directory: StagingDirectory, Email: "t@example.com"})
	m.markIssued([]string{"a.example.com"})

	soon := time.Now().AddDate(0, 0, 10)
	rep, err := m.RenewDue(nil, RenewOptions{RenewDays: 30, Certs: []CertRef{
		{Domains: []string{"*.wild.example.com"}, NotAfter: soon},
		{Domains: []string{"unmarked.example.com"}, NotAfter: soon},
	}})
	if err != nil {
		t.Fatalf("RenewDue 不应返回错误: %v", err)
	}
	joined := strings.Join(rep.ExpiringSoon, "|")
	if !strings.Contains(joined, "泛域名") || !strings.Contains(joined, "无签发标记") {
		t.Fatalf("已配置时原因标注不符: %s", joined)
	}
}

// TestRenewDueIssuedPath 注入假订单链路验证成功续期归类。
func TestRenewDueIssuedPath(t *testing.T) {
	const dir = StagingDirectory
	m := newRenewTestManager(t, Conf{Directory: dir, Email: "t@example.com"})
	m.markIssued([]string{"a.example.com"})

	origCreate, origValidate := createOrderHook, validateOrderHook
	t.Cleanup(func() { createOrderHook, validateOrderHook = origCreate, origValidate })
	createOrderHook = func(_ *Manager, domains []string, chType string, staging bool) (*Order, error) {
		if staging != true || chType != "http-01" {
			t.Fatalf("下单参数不符: staging=%v chType=%s", staging, chType)
		}
		return &Order{ID: "o1", Domains: domains, Status: "pending"}, nil
	}
	validateOrderHook = func(_ *Manager, id string) (*Order, error) {
		return &Order{ID: id, Status: "issued", Message: "ok"}, nil
	}

	rep, err := m.RenewDue(nil, RenewOptions{RenewDays: 30, Certs: []CertRef{
		{Domains: []string{"a.example.com"}, NotAfter: time.Now().AddDate(0, 0, 5)},
	}})
	if err != nil {
		t.Fatalf("RenewDue 不应返回错误: %v", err)
	}
	if len(rep.Renewed) != 1 || rep.Renewed[0] != "a.example.com" {
		t.Fatalf("应续期成功: %+v", rep)
	}
}
