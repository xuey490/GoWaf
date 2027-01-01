package llm

import "strings"

// lower / hasPrefix / contains 是 strings 包的窄封装，供目录匹配使用，
// 统一大小写处理并保证 nil 安全。

func lower(s string) string { return strings.ToLower(s) }

func hasPrefix(s, prefix string) bool { return strings.HasPrefix(s, prefix) }

func contains(s, sub string) bool { return strings.Contains(s, sub) }
