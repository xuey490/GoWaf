package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// loadFromYAML 从临时 YAML 文件加载配置（走完整的 Load → applyDefaults → Validate 链路）。
// 参数 t：测试句柄；参数 yamlText：配置原文。
// 返回 *Config：加载成功后的配置；失败时直接 Fatal。
func loadFromYAML(t *testing.T, yamlText string) *Config {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.yaml")
	if err := os.WriteFile(path, []byte(yamlText), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("配置加载失败: %v", err)
	}
	return cfg
}

// baseCfgYAML 最小合法配置骨架：只满足 Validate 的硬性约束。
func baseCfgYAML(extra string) string {
	return "server:\n" +
		"  listen: \"127.0.0.1:18080\"\n" +
		"  admin_listen: \"127.0.0.1:18081\"\n" +
		extra +
		"engine:\n  block_score: 60\n  challenge_score: 30\n"
}

// TestDataPlaneTimeoutDefaults 未配置时读超时默认 60 秒、写超时默认关闭、
// max_inflight 默认 0（关）、mTLS 默认 none——与契约第 3 节一致。
func TestDataPlaneTimeoutDefaults(t *testing.T) {
	cfg := loadFromYAML(t, baseCfgYAML(""))
	if got := cfg.Server.DataReadTimeout(); got != 60*time.Second {
		t.Fatalf("读超时默认应为 60s，实际 %v", got)
	}
	if got := cfg.Server.DataWriteTimeout(); got != 0 {
		t.Fatalf("写超时默认应为 0（关），实际 %v", got)
	}
	if cfg.Server.MaxInflight != 0 {
		t.Fatalf("max_inflight 默认应为 0，实际 %d", cfg.Server.MaxInflight)
	}
	if cfg.TLS.TLSClientAuth != "none" {
		t.Fatalf("tls.client_auth 默认应为 none，实际 %q", cfg.TLS.TLSClientAuth)
	}
}

// TestExplicitZeroReadTimeout 显式 read_timeout: 0 必须表示「关闭」而不是
// 被默认值覆盖——这是用指针类型区分「未配置」的意义所在。
func TestExplicitZeroReadTimeout(t *testing.T) {
	cfg := loadFromYAML(t, baseCfgYAML("  read_timeout: 0\n"))
	if got := cfg.Server.DataReadTimeout(); got != 0 {
		t.Fatalf("显式 read_timeout: 0 应关闭读超时，实际 %v", got)
	}
}

// TestExplicitTimeouts 显式配置的秒数/时长写法都要按配置值生效。
func TestExplicitTimeouts(t *testing.T) {
	cfg := loadFromYAML(t, baseCfgYAML("  read_timeout: 45\n  write_timeout: 10s\n  max_inflight: 200\n"))
	if got := cfg.Server.DataReadTimeout(); got != 45*time.Second {
		t.Fatalf("read_timeout: 45 应为 45s，实际 %v", got)
	}
	if got := cfg.Server.DataWriteTimeout(); got != 10*time.Second {
		t.Fatalf("write_timeout: 10s 应为 10s，实际 %v", got)
	}
	if cfg.Server.MaxInflight != 200 {
		t.Fatalf("max_inflight 应为 200，实际 %d", cfg.Server.MaxInflight)
	}
}

// TestMTLSRequire 保留 require 模式与 CA 目录配置。
func TestMTLSRequire(t *testing.T) {
	cfg := loadFromYAML(t, baseCfgYAML("")+"tls:\n  client_auth: require\n  client_ca_dir: \"data/ca\"\n")
	if cfg.TLS.TLSClientAuth != "require" {
		t.Fatalf("client_auth 应保留 require，实际 %q", cfg.TLS.TLSClientAuth)
	}
	if cfg.TLS.TLSClientCADir != "data/ca" {
		t.Fatalf("client_ca_dir 应保留原值，实际 %q", cfg.TLS.TLSClientCADir)
	}
}

// TestValidateMTLS 非法 client_auth 值拒绝启动；require 而无 ca_dir 拒绝启动。
func TestValidateMTLS(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.yaml")
	bad := baseCfgYAML("") + "tls:\n  client_auth: optional\n"
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "client_auth") {
		t.Fatalf("client_auth=optional 应被拒绝，实际 err=%v", err)
	}
	path2 := filepath.Join(dir, "bad2.yaml")
	bad2 := baseCfgYAML("") + "tls:\n  client_auth: require\n"
	if err := os.WriteFile(path2, []byte(bad2), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path2); err == nil || !strings.Contains(err.Error(), "client_ca_dir") {
		t.Fatalf("require 而无 ca_dir 应被拒绝，实际 err=%v", err)
	}
}
