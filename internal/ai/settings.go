// Package ai 是 GoWAF 的 AI 安全助手：助手循环（goai 工具调用）、入侵事件
// 评估、规则优化建议、异常候选探测与自动接管封禁。
//
// 安全边界（与 internal/waftools 配合）：所有模型触达的写能力都注册在
// waftools，经「自主等级 × 风险分级」门禁与工具审计；critical 永不自动执行；
// 自动封禁另有硬排除清单与预算限制。LLM 只能通过评估/建议影响防线，
// 规则与设置的最终生效都走既有人工审批管线。
package ai

// ai.* 设置键（settings 表）。控制台经 /api/ai/settings 读写，保存后 rt.Reload 生效。
const (
	KeyEnabled          = "ai.enabled"                       // 总开关，默认 false
	KeyDefaultProvider  = "ai.default_provider"              // 默认服务商 ID
	KeyDefaultModel     = "ai.default_model"                 // 默认模型 ID
	KeyAutonomy         = "ai.autonomy"                      // low/medium/high/god
	KeyMaxSteps         = "ai.max_steps"                     // 单轮最大工具步数
	KeyContextTurns     = "ai.context_turns"                 // 携带历史轮数（0=关闭）
	KeyMaskSensitive    = "ai.mask_sensitive"                // 外发脱敏开关
	KeySaveHistory      = "ai.save_history"                  // 对话落库开关
	KeySystemPrompt     = "ai.system_prompt"                 // 系统提示覆盖
	KeyTimeoutS         = "ai.timeout_s"                     // 单次调用超时（秒）
	KeyMaxTokens        = "ai.max_tokens"                    // 单次输出上限
	KeyMaxConcurrency   = "ai.max_concurrency"               // 每服务商并发上限
	KeyBudgetTokens     = "ai.budget.daily_tokens"           // 日 token 预算，0=不限
	KeyBudgetAutoBans   = "ai.budget.daily_auto_bans"        // 日自动封禁上限
	KeyBudgetHourly     = "ai.budget.max_auto_bans_per_hour" // 每小时自动封禁上限
	KeyAutoTriage       = "ai.auto_triage.enabled"           // 计划性批量评估开关
	KeyAutoTriageScore  = "ai.auto_triage.min_score"         // 灰区最低分
	KeyAutoBlock        = "ai.auto_block.enabled"            // 自动接管开关
	KeyAutoBlockMinConf = "ai.auto_block.min_confidence"     // 自动接管封禁最低置信度（0.5-1.0，默认 0.6）
	KeyAutoBlockKill    = "ai.auto_block.kill_switch"        // 一键停止并释放 AI 封禁
	KeyAnomalyEnabled   = "ai.anomaly.enabled"               // 候选探测层开关
	KeyRuleMaxFP        = "ai.ruleopt.max_fp_hits"           // 建议规则良性样本误伤上限
	KeyRuleObserveH     = "ai.ruleopt.observe_hours"         // 观察期小时数
)

// 自主等级取值。
const (
	AutonomyLow    = "low"
	AutonomyMedium = "medium"
	AutonomyHigh   = "high"
	AutonomyGod    = "god"
)

// DefaultSettings 返回 ai.* 键的默认值（首次写入 settings 表 / 兜底读取共用）。
func DefaultSettings() map[string]string {
	return map[string]string{
		KeyEnabled:          "false",
		KeyDefaultProvider:  "",
		KeyDefaultModel:     "",
		KeyAutonomy:         AutonomyLow,
		KeyMaxSteps:         "40",
		KeyContextTurns:     "60",
		KeyMaskSensitive:    "true",
		KeySaveHistory:      "true",
		KeySystemPrompt:     "",
		KeyTimeoutS:         "120",
		KeyMaxTokens:        "4096",
		KeyMaxConcurrency:   "4",
		KeyBudgetTokens:     "2000000",
		KeyBudgetAutoBans:   "200",
		KeyBudgetHourly:     "20",
		KeyAutoTriage:       "false",
		KeyAutoTriageScore:  "20",
		KeyAutoBlock:        "false",
		KeyAutoBlockMinConf: "0.6",
		KeyAutoBlockKill:    "false",
		KeyAnomalyEnabled:   "false",
		KeyRuleMaxFP:        "1",
		KeyRuleObserveH:     "72",
	}
}

// AllowedSetting 报告键是否允许经 /api/ai/settings 修改（白名单）。
func AllowedSetting(key string) bool {
	_, ok := DefaultSettings()[key]
	return ok
}
