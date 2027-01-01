// Package waftools 是 GoWAF 的内置工具注册表：把事件/封禁/规则/评估等能力
// 以「名称 + JSON Schema + 风险等级 + 处理函数」的形式注册，供两条传输共享：
// ① 进程内 function calling（internal/ai 助手与评估管线）；
// ② stdio MCP 服务端（internal/mcp，`gowaf mcp` 子命令）。
//
// 本包只定义工具与执行环境，不做风险决策——「该不该执行」由 internal/ai
// 的 policy（自主等级 × 风险分级）在调用入口统一裁决。
package waftools

import (
	"context"
	"encoding/json"
	"sync"

	"gowaf/internal/runtime"
	"gowaf/internal/store"
)

// 工具风险分级。决定自主等级策略下的自动化上限：
//   low      只读查询
//   medium   可逆或影响单 IP（临时封禁/解封/生成建议/发起评估）
//   high     影响面大（永久封禁/应用规则/停用规则）
//   critical 改变安全基线（修改设置），任何等级都不自动执行
const (
	RiskLow      = "low"
	RiskMedium   = "medium"
	RiskHigh     = "high"
	RiskCritical = "critical"
)

// ValidRisk 报告风险字符串是否合法。
func ValidRisk(r string) bool {
	switch r {
	case RiskLow, RiskMedium, RiskHigh, RiskCritical:
		return true
	}
	return false
}

// Env 是一次工具调用的运行环境：进程内实现直调 Store/RT，不经 HTTP。
type Env struct {
	Store    *store.Store     // 存储层
	RT       *runtime.Runtime // 运行时中枢（引擎/封禁表/名单/设置）
	Operator string           // 操作者（会话用户名或 system:ai）
}

// Def 描述一个工具。
type Def struct {
	Name        string // 工具名，如 waf_events
	Description string // 中文说明，供模型理解用途
	InputSchema string // 入参 JSON Schema（字符串，注册时转 RawMessage）
	Risk        string // 风险分级（Risk* 常量）
	Perm        string // 所需权限键（仅 stdio/API Token 路径校验用）
	Handler     func(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error)
}

var (
	mu       sync.RWMutex
	registry = map[string]Def{}
	order    []string
)

// Register 注册或覆盖一个工具。重复注册同名工具以最后一次为准
//（ai 包启动时会补注册 ai_* 工具）。
func Register(d Def) {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := registry[d.Name]; !ok {
		order = append(order, d.Name)
	}
	registry[d.Name] = d
}

// Lookup 按名查找工具。
func Lookup(name string) (Def, bool) {
	mu.RLock()
	defer mu.RUnlock()
	d, ok := registry[name]
	return d, ok
}

// List 按注册顺序返回全部工具。
func List() []Def {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Def, 0, len(order))
	for _, n := range order {
		out = append(out, registry[n])
	}
	return out
}
