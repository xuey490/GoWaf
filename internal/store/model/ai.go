package model

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// AIProvider 服务商接入点：一行 = 一个厂商 × Base URL × 密钥的组合，
// 同一厂商可建多条（如 Llama 分别走官方与本地 Ollama）。密钥经 AES-256-GCM
// 加密后存 api_key_enc，任何 API 都不回传明文。
type AIProvider struct {
	ID           uint   `gorm:"primaryKey;autoIncrement" json:"id"`
	Name         string `gorm:"column:name;size:64;not null" json:"name"`
	Vendor       string `gorm:"column:vendor;size:32;not null" json:"vendor"`
	Protocol     string `gorm:"column:protocol;size:24;not null" json:"protocol"`
	BaseURL      string `gorm:"column:base_url;size:255;not null" json:"baseUrl"`
	ModelsURL    string `gorm:"column:models_url;size:255;not null;default:''" json:"modelsUrl"`
	APIKeyEnc    string `gorm:"column:api_key_enc;size:1024;not null;default:''" json:"-"`
	KeyID        string `gorm:"column:key_id;size:16;not null;default:v1" json:"-"`
	Proxy        string `gorm:"column:proxy;size:255;not null;default:''" json:"proxy"`
	AllowPrivate int    `gorm:"column:allow_private;not null;default:0" json:"allowPrivate"`
	ExtraHeaders string `gorm:"column:extra_headers;size:1024;not null;default:'{}'" json:"extraHeaders"`
	Enabled      int    `gorm:"column:enabled;not null;default:1" json:"enabled"`
	LastTestAt   int64  `gorm:"column:last_test_at;not null;default:0" json:"lastTestAt"`
	LastTestOK   int    `gorm:"column:last_test_ok;not null;default:-1" json:"lastTestOk"`
	LastError    string `gorm:"column:last_error;size:255;not null;default:''" json:"lastError"`
	CreatedAt    int64  `gorm:"column:created_at;not null" json:"createdAt"`
	// autoUpdateTime:milli 防御裸 Update：缺省约定会按 Unix 秒填充（见 019 迁移注释）。
	UpdatedAt int64 `gorm:"column:updated_at;not null;autoUpdateTime:milli" json:"updatedAt"`

	// ModelCount 模型数量：列表页聚合填充，非数据库列。
	ModelCount int64 `gorm:"-" json:"modelCount"`
	// APIKeySet/APIKeyMasked 密钥展示：永远只回掩码。
	APIKeySet    bool   `gorm:"-" json:"apiKeySet"`
	APIKeyMasked string `gorm:"-" json:"apiKeyMasked"`
	// DefaultModel 该服务商下的默认模型 ID，列表页聚合填充。
	DefaultModel string `gorm:"-" json:"defaultModel"`
}

// TableName 指定 AIProvider 对应表名。
func (AIProvider) TableName() string { return "ai_providers" }

// 协议常量见 internal/llm（ProtocolOpenAIChat 等），存储层只存字符串。

// AIModel 服务商下的模型：source=catalog 来自刷新，manual 来自手动添加。
type AIModel struct {
	ID            uint   `gorm:"primaryKey;autoIncrement" json:"id"`
	ProviderID    uint   `gorm:"column:provider_id;not null;index" json:"providerId"`
	ModelID       string `gorm:"column:model_id;size:128;not null;uniqueIndex:uidx_ai_model" json:"modelId"`
	DisplayName   string `gorm:"column:display_name;size:128;not null;default:''" json:"displayName"`
	Source        string `gorm:"column:source;size:16;not null;default:catalog" json:"source"`
	Enabled       int    `gorm:"column:enabled;not null;default:1" json:"enabled"`
	IsDefault     int    `gorm:"column:is_default;not null;default:0" json:"isDefault"`
	ContextWindow int    `gorm:"column:context_window;not null;default:0" json:"contextWindow"`
	SupportsTools int    `gorm:"column:supports_tools;not null;default:1" json:"supportsTools"`
	LastTestAt    int64  `gorm:"column:last_test_at;not null;default:0" json:"lastTestAt"`
	LastError     string `gorm:"column:last_error;size:255;not null;default:''" json:"lastError"`
	CreatedAt     int64  `gorm:"column:created_at;not null" json:"createdAt"`
	UpdatedAt     int64  `gorm:"column:updated_at;not null;autoUpdateTime:milli" json:"updatedAt"`
}

// TableName 指定 AIModel 对应表名。
func (AIModel) TableName() string { return "ai_models" }

// AIConversation 助手会话；保存历史关闭时不落库。
type AIConversation struct {
	ID        string `gorm:"column:id;primaryKey;size:32" json:"id"`
	Title     string `gorm:"column:title;size:128;not null;default:''" json:"title"`
	Model     string `gorm:"column:model;size:128;not null;default:''" json:"model"`
	CreatedAt int64  `gorm:"column:created_at;not null" json:"createdAt"`
	// autoUpdateTime:milli 全库时间统一毫秒；缺省约定按秒填充会让历史列表排序错乱。
	UpdatedAt    int64 `gorm:"column:updated_at;not null;autoUpdateTime:milli" json:"updatedAt"`
	MessageCount int   `gorm:"column:message_count;not null;default:0" json:"messageCount"`
}

// TableName 指定 AIConversation 对应表名。
func (AIConversation) TableName() string { return "ai_conversations" }

// AIMessage 会话消息。role: user/assistant/tool；tool_calls 存 assistant 发起的调用 JSON。
type AIMessage struct {
	ID             int64  `gorm:"primaryKey;autoIncrement" json:"id"`
	ConversationID string `gorm:"column:conversation_id;size:32;not null" json:"conversationId"`
	Role           string `gorm:"column:role;size:16;not null" json:"role"`
	Content        string `gorm:"column:content;type:text" json:"content"`
	ToolCalls      string `gorm:"column:tool_calls;type:text;not null;default:'[]'" json:"toolCalls"`
	TokensIn       int    `gorm:"column:tokens_in;not null;default:0" json:"tokensIn"`
	TokensOut      int    `gorm:"column:tokens_out;not null;default:0" json:"tokensOut"`
	LatencyMS      int64  `gorm:"column:latency_ms;not null;default:0" json:"latencyMs"`
	CreatedAt      int64  `gorm:"column:created_at;not null" json:"createdAt"`
}

// TableName 指定 AIMessage 对应表名。
func (AIMessage) TableName() string { return "ai_messages" }

// AIAssessment 事件评估结果。verdict: benign/suspicious/malicious；
// recommended: none/monitor/challenge/ban/propose_rule；status: pending/applied/dismissed/false_positive。
type AIAssessment struct {
	ID           int64   `gorm:"primaryKey;autoIncrement" json:"id"`
	EventID      uint    `gorm:"column:event_id;not null;default:0" json:"eventId"`
	IP           string  `gorm:"column:ip;size:64;not null;default:''" json:"ip"`
	Site         string  `gorm:"column:site;size:64;not null;default:''" json:"site"`
	Verdict      string  `gorm:"column:verdict;size:16;not null" json:"verdict"`
	Confidence   float64 `gorm:"column:confidence;not null" json:"confidence"`
	AttackType   string  `gorm:"column:attack_type;size:32;not null;default:''" json:"attackType"`
	Summary      string  `gorm:"column:summary;type:text" json:"summary"`
	Evidence     string  `gorm:"column:evidence;type:text;not null;default:'[]'" json:"evidence"`
	Recommended  string  `gorm:"column:recommended;size:16;not null;default:none" json:"recommended"`
	BanTTLS      int64   `gorm:"column:ban_ttl_s;not null;default:0" json:"banTtlS"`
	ProposedRule string  `gorm:"column:proposed_rule;type:text;not null;default:''" json:"proposedRule"`
	FPRisk       string  `gorm:"column:fp_risk;size:8;not null;default:low" json:"fpRisk"`
	RuleGap      int     `gorm:"column:rule_gap;not null;default:0" json:"ruleGap"`
	Source       string  `gorm:"column:source;size:16;not null;default:manual" json:"source"`
	Model        string  `gorm:"column:model;size:128;not null;default:''" json:"model"`
	TokensIn     int     `gorm:"column:tokens_in;not null;default:0" json:"tokensIn"`
	TokensOut    int     `gorm:"column:tokens_out;not null;default:0" json:"tokensOut"`
	LatencyMS    int64   `gorm:"column:latency_ms;not null;default:0" json:"latencyMs"`
	Status       string  `gorm:"column:status;size:16;not null;default:pending" json:"status"`
	ActionDetail string  `gorm:"column:action_detail;size:512;not null;default:'{}'" json:"actionDetail"`
	CreatedAt    int64   `gorm:"column:created_at;not null" json:"createdAt"`
}

// TableName 指定 AIAssessment 对应表名。
func (AIAssessment) TableName() string { return "ai_assessments" }

// AIRuleProposal 规则建议。type: add/modify/disable/exception；
// status: pending/applied/observing/promoted/rolled_back/rejected/expired。
type AIRuleProposal struct {
	ID           int64  `gorm:"primaryKey;autoIncrement" json:"id"`
	Type         string `gorm:"column:type;size:16;not null" json:"type"`
	RuleID       string `gorm:"column:rule_id;size:64;not null;default:''" json:"ruleId"`
	Before       string `gorm:"column:before;type:text;not null;default:'{}'" json:"before"`
	After        string `gorm:"column:after;type:text" json:"after"`
	Rationale    string `gorm:"column:rationale;type:text" json:"rationale"`
	TestEvidence string `gorm:"column:test_evidence;type:text;not null;default:'{}'" json:"testEvidence"`
	AssessmentID int64  `gorm:"column:assessment_id;not null;default:0" json:"assessmentId"`
	Status       string `gorm:"column:status;size:16;not null;default:pending" json:"status"`
	CreatedBy    string `gorm:"column:created_by;size:64;not null;default:''" json:"createdBy"`
	ReviewedBy   string `gorm:"column:reviewed_by;size:64;not null;default:''" json:"reviewedBy"`
	AppliedAt    int64  `gorm:"column:applied_at;not null;default:0" json:"appliedAt"`
	ObserveUntil int64  `gorm:"column:observe_until;not null;default:0" json:"observeUntil"`
	CreatedAt    int64  `gorm:"column:created_at;not null" json:"createdAt"`
	UpdatedAt    int64  `gorm:"column:updated_at;not null;autoUpdateTime:milli" json:"updatedAt"`
}

// TableName 指定 AIRuleProposal 对应表名。
func (AIRuleProposal) TableName() string { return "ai_rule_proposals" }

// AIToolCall 工具调用审计（含被门禁拦截的调用）。
type AIToolCall struct {
	ID             int64  `gorm:"primaryKey;autoIncrement" json:"id"`
	ConversationID string `gorm:"column:conversation_id;size:32;not null;default:''" json:"conversationId"`
	AssessmentID   int64  `gorm:"column:assessment_id;not null;default:0" json:"assessmentId"`
	Tool           string `gorm:"column:tool;size:64;not null" json:"tool"`
	Risk           string `gorm:"column:risk;size:8;not null" json:"risk"`
	Decision       string `gorm:"column:decision;size:16;not null" json:"decision"`
	Args           string `gorm:"column:args;type:text;not null;default:''" json:"args"`
	ResultDigest   string `gorm:"column:result_digest;type:text;not null;default:''" json:"resultDigest"`
	OK             int    `gorm:"column:ok;not null;default:1" json:"ok"`
	DurationMS     int64  `gorm:"column:duration_ms;not null;default:0" json:"durationMs"`
	Operator       string `gorm:"column:operator;size:64;not null;default:''" json:"operator"`
	CreatedAt      int64  `gorm:"column:created_at;not null" json:"createdAt"`
}

// TableName 指定 AIToolCall 对应表名。
func (AIToolCall) TableName() string { return "ai_tool_calls" }

// AIUsageDaily 每日用量汇总（天 × 服务商 × 模型）。
type AIUsageDaily struct {
	Day        string `gorm:"column:day;primaryKey;size:10" json:"day"`
	ProviderID uint   `gorm:"column:provider_id;primaryKey" json:"providerId"`
	Model      string `gorm:"column:model;primaryKey;size:128" json:"model"`
	Calls      int64  `gorm:"column:calls;not null;default:0" json:"calls"`
	TokensIn   int64  `gorm:"column:tokens_in;not null;default:0" json:"tokensIn"`
	TokensOut  int64  `gorm:"column:tokens_out;not null;default:0" json:"tokensOut"`
}

// TableName 指定 AIUsageDaily 对应表名。
func (AIUsageDaily) TableName() string { return "ai_usage_daily" }

// ParseStrings 把 JSON 数组字符串解析为字符串切片（categories/rule_ids/evidence 等）。
// 参数 s：JSON 数组文本；解析失败或为空时返回空切片。
func ParseStrings(s string) []string {
	var out []string
	_ = json.Unmarshal([]byte(s), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

// Compact 把文本压缩为单行（截断到 max 字符），用于日志与摘要。
// 按字节截断时回退到 UTF-8 字符边界，避免把多字节字符切成两半产生非法编码。
func Compact(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > max {
		s = s[:max]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "…"
	}
	return s
}
