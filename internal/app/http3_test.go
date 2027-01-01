package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
)

// selfSignedCert 生成 127.0.0.1 自签证书（测试用）。
func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestHTTP3ServerRoundTrip 验证 HTTP/3 监听与同一 Handler 的真实请求往返。
func TestHTTP3ServerRoundTrip(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("UDP 监听不可用: %v", err)
	}
	cert := selfSignedCert(t)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Proto", r.Proto)
		_, _ = io.WriteString(w, "h3-ok")
	})
	srv := newHTTP3Server(pc.LocalAddr().String(), &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h3"},
	}, h)
	go func() { _ = srv.Serve(pc) }()
	defer srv.Close()

	tr := &http3.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h3"}}}
	defer tr.Close()
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	resp, err := client.Get("https://" + pc.LocalAddr().String() + "/ping")
	if err != nil {
		t.Fatalf("HTTP/3 请求失败: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != "h3-ok" {
		t.Fatalf("响应不符: status=%d body=%q", resp.StatusCode, body)
	}
	if resp.ProtoMajor != 3 {
		t.Fatalf("期望 HTTP/3，实际 %s", resp.Proto)
	}
}

// TestH3AltSvc 验证 Alt-Svc 端口提取。
func TestH3AltSvc(t *testing.T) {
	if got := h3AltSvc("0.0.0.0:443"); got != `h3=":443"; ma=86400` {
		t.Fatalf("Alt-Svc 不符: %s", got)
	}
	if got := h3AltSvc("[::]:8443"); got != `h3=":8443"; ma=86400` {
		t.Fatalf("Alt-Svc 不符: %s", got)
	}
	if got := h3AltSvc(":443"); got != `h3=":443"; ma=86400` {
		t.Fatalf("Alt-Svc 不符: %s", got)
	}
}
