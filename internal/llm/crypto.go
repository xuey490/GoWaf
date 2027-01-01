package llm

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 主密钥来源优先级：环境变量 GOWAF_AI_MASTER_KEY（base64 标准编码，32 字节）
// > <baseDir>/ai/master.key（首次使用时生成，0600）。密钥文件随数据目录备份，
// 丢失后历史密文不可解密，需重新录入服务商密钥。
const (
	MasterKeyEnv  = "GOWAF_AI_MASTER_KEY"
	encPrefix     = "enc:v1:"
	aesKeyLen     = 32
)

// ErrKeyEncryptedFormat 表示密文前缀不是 enc:v1:（库里出现脏数据）。
var ErrKeyEncryptedFormat = errors.New("密文格式不是 enc:v1:")

// Crypto 持有进程级 AES-256-GCM 主密钥。
type Crypto struct {
	key []byte // 32 字节主密钥
}

// NewCrypto 加载或生成主密钥。
// 参数 baseDir：数据目录（密钥文件位于 baseDir/ai/master.key）。
// 返回 (*Crypto, error)：密钥实例；环境变量解码失败或密钥文件读写失败时返回错误。
func NewCrypto(baseDir string) (*Crypto, error) {
	if v := os.Getenv(MasterKeyEnv); v != "" {
		k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v))
		if err != nil {
			return nil, fmt.Errorf("解析 %s: %w", MasterKeyEnv, err)
		}
		if len(k) != aesKeyLen {
			return nil, fmt.Errorf("%s 长度必须为 %d 字节", MasterKeyEnv, aesKeyLen)
		}
		return &Crypto{key: k}, nil
	}
	path := filepath.Join(baseDir, "ai", "master.key")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) == aesKeyLen {
		return &Crypto{key: []byte(strings.TrimSpace(string(b)))}, nil
	}
	k := make([]byte, aesKeyLen)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("生成主密钥: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, k, 0o600); err != nil {
		return nil, fmt.Errorf("写入主密钥文件: %w", err)
	}
	return &Crypto{key: k}, nil
}

// Encrypt 用 AES-256-GCM 加密明文并加 enc:v1: 前缀。
// 参数 plain：明文（API Key）；参数 aad：附加认证数据（一般用服务商行 ID），
// 防止密文被搬到别的行解密。
// 返回 (string, error)：密文；加密失败时返回错误。
func (c *Crypto) Encrypt(plain, aad string) (string, error) {
	if plain == "" {
		return "", nil
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nil, nonce, []byte(plain), []byte(aad))
	buf := append(nonce, ct...)
	return encPrefix + base64.StdEncoding.EncodeToString(buf), nil
}

// Decrypt 解开 Encrypt 产出的密文。AAD 必须与加密时一致。
func (c *Crypto) Decrypt(enc, aad string) (string, error) {
	if enc == "" {
		return "", nil
	}
	if !hasPrefix(enc, encPrefix) {
		return "", ErrKeyEncryptedFormat
	}
	raw, err := base64.StdEncoding.DecodeString(enc[len(encPrefix):])
	if err != nil {
		return "", fmt.Errorf("密文 base64 解码失败: %w", err)
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("密文长度不足")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(aad))
	if err != nil {
		return "", fmt.Errorf("解密失败（主密钥不匹配或 AAD 不符）: %w", err)
	}
	return string(plain), nil
}

// MaskKey 生成密钥掩码：保留前 4 位与后 4 位，中间 ****；短密钥全掩码。
func MaskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + "****" + key[len(key)-4:]
}
