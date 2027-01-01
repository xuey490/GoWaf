package llm

import "testing"

// mustCrypto 测试用主密钥（临时目录自动生成）。
func mustCrypto(t *testing.T) *Crypto {
	t.Helper()
	c, err := NewCrypto(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return c
}
