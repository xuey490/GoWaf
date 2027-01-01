package llm

import (
	"strings"
	"testing"
)

func TestCryptoRoundTrip(t *testing.T) {
	c, err := NewCrypto(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	enc, err := c.Encrypt("sk-test-key", "provider|1|v1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "enc:v1:") {
		t.Fatalf("前缀错误: %s", enc[:12])
	}
	got, err := c.Decrypt(enc, "provider|1|v1")
	if err != nil || got != "sk-test-key" {
		t.Fatalf("解密失败: %v %q", err, got)
	}
	if _, err := c.Decrypt(enc, "provider|2|v1"); err == nil {
		t.Fatal("AAD 不匹配应当失败")
	}
}

func TestMaskKey(t *testing.T) {
	if MaskKey("sk-1234567890abcdef") != "sk-1****cdef" {
		t.Fatalf("mask=%q", MaskKey("sk-1234567890abcdef"))
	}
	if MaskKey("short") != "****" {
		t.Fatal("短密钥应全掩码")
	}
	if MaskKey("") != "" {
		t.Fatal("空密钥应返回空")
	}
}

func TestValidateBaseURL(t *testing.T) {
	good := []string{
		"https://api.deepseek.com/v1",
		"http://api.openai.com/v1",
	}
	for _, u := range good {
		if _, err := ValidateBaseURL(u, false); err != nil {
			t.Fatalf("%s 应放行: %v", u, err)
		}
	}
	blocked := []string{
		"http://127.0.0.1:11434/v1",
		"http://localhost:8000/v1",
		"http://192.168.1.10/v1",
		"http://169.254.169.254/latest",
		"ftp://example.com",
	}
	for _, u := range blocked {
		if _, err := ValidateBaseURL(u, false); err == nil {
			t.Fatalf("%s 应拒绝", u)
		}
	}
	if _, err := ValidateBaseURL("http://127.0.0.1:11434/v1", true); err != nil {
		t.Fatalf("allowPrivate 应放行: %v", err)
	}
}
