package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gowaf/internal/acme"
	"gowaf/internal/config"
)

// TestMaxInflightMiddleware 在途上限：两个在途请求占满后，第三个请求立即
// 503（Retry-After: 5）；前两个完成后恢复放行。
func TestMaxInflightMiddleware(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		w.WriteHeader(http.StatusOK)
	})
	h := maxInflightMiddleware(2, next)

	do := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "http://x/", nil)
		h.ServeHTTP(w, req)
		return w
	}

	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			recs[i] = do()
		}(i)
	}
	// 等前两个进入 next（说明中间件已放行两条在途）
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("等待在途请求超时")
		}
	}
	// 第三个请求应被上限拦截
	w := do()
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("第 3 个请求应 503，实际 %d", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After 应为 5，实际 %q", got)
	}

	close(release)
	wg.Wait()
	for i, rec := range recs {
		if rec.Code != http.StatusOK {
			t.Fatalf("在途请求 %d 应 200，实际 %d", i+1, rec.Code)
		}
	}
}

// writeTestCert 生成一张自签证书写入 <dir>/<domain>/fullchain.pem。
// 参数 dir：证书根目录；参数 domain：主域名；参数 notAfter：有效期止。
// 返回 time.Time：写入口径的 NotAfter（供调用方宽松比对）。
func writeTestCert(t *testing.T, dir, domain string, notAfter time.Time) time.Time {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: domain},
		DNSNames:     []string{domain},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, domain)
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(filepath.Join(sub, "fullchain.pem"), pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return notAfter
}

// TestScanCertRefs 目录扫描拼装 CertRef：有效证书域名与有效期入清单；
// 损坏 PEM 跳过；空目录返回空。
func TestScanCertRefs(t *testing.T) {
	dir := t.TempDir()
	if got := scanCertRefs(config.TLS{CertDir: dir}); len(got) != 0 {
		t.Fatalf("空目录应返回空清单，实际 %d", len(got))
	}
	notAfter := writeTestCert(t, dir, "renew.example.com", time.Now().AddDate(0, 0, 5))
	writeTestCert(t, dir, "broken.example.com", time.Now().AddDate(0, 0, 5))
	if err := os.WriteFile(filepath.Join(dir, "broken.example.com", "fullchain.pem"), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	refs := scanCertRefs(config.TLS{CertDir: dir})
	if len(refs) != 1 {
		t.Fatalf("损坏证书应跳过，实际 %d 条: %+v", len(refs), refs)
	}
	if refs[0].Domains[0] != "renew.example.com" {
		t.Fatalf("主域名应为 renew.example.com，实际 %v", refs[0].Domains)
	}
	if refs[0].NotAfter.Sub(notAfter) > time.Second || notAfter.Sub(refs[0].NotAfter) > time.Second {
		t.Fatalf("NotAfter 偏差过大: %v vs %v", refs[0].NotAfter, notAfter)
	}
}

// TestBuildRenewSummary 续期报告摘要拼接。
func TestBuildRenewSummary(t *testing.T) {
	if empty := buildRenewSummary(acme.RenewReport{}); empty != "" {
		t.Fatalf("空报告摘要应为空串，实际 %q", empty)
	}
	rep := acme.RenewReport{
		Renewed:      []string{"a.com"},
		Failed:       []acme.RenewFail{{Domain: "b.com", Err: "dns"}},
		ExpiringSoon: []string{"c.com: 手动"},
	}
	got := buildRenewSummary(rep)
	for _, want := range []string{"续期成功: a.com", "续期失败: b.com(dns)", "到期临近未续: c.com: 手动"} {
		if !strings.Contains(got, want) {
			t.Fatalf("摘要缺少 %q: %s", want, got)
		}
	}
}

// TestAcmeRenewOnceIdle 安全空转：ACME 为 nil 时不 panic；ctx 取消后循环退出。
func TestAcmeRenewOnceIdle(t *testing.T) {
	acmeRenewOnce(context.Background(), nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		acmeRenewLoop(ctx, nil, nil)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("取消 ctx 后续期循环应立即退出")
	}
}
