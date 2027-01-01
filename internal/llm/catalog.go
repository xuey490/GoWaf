// Package llm 是 GoWAF 的大模型接入层：厂商目录、密钥加密、出站 HTTP 守卫、
// 协议适配（基于开源引擎 github.com/zendev-sh/goai v0.11.0）与模型列表拉取。
//
// 边界：本包不感知 WAF 业务（不 import runtime/edge），只负责「把一个
// ai_providers 行 + 模型 ID 变成一个可调用的 provider.LanguageModel」；
// 门禁、审计、预算、脱敏等安全语义由 internal/ai 与 internal/waftools 负责。
package llm

// Vendor 厂商标识（ai_providers.vendor 取值）。
const (
	VendorOpenAI    = "openai"
	VendorGemini    = "gemini"
	VendorAnthropic = "anthropic"
	VendorMeta      = "meta"
	VendorGrok      = "grok"
	VendorGLM       = "glm"
	VendorDeepSeek  = "deepseek"
	VendorDoubao    = "doubao"
	VendorQwen      = "qwen"
	VendorKimi      = "kimi"
	VendorMiniMax   = "minimax"
	VendorOllama    = "ollama"
	VendorVLLM      = "vllm"
	VendorCustom    = "custom"
)

// VendorInfo 厂商目录条目：只提供默认值，表单可覆盖。
type VendorInfo struct {
	Vendor           string `json:"vendor"`           // 厂商标识
	Label            string `json:"label"`            // 展示名
	Protocol         string `json:"protocol"`         // 默认请求协议
	BaseURL          string `json:"baseUrl"`          // 默认 Base URL
	ModelsURL        string `json:"modelsUrl"`        // 默认模型列表地址，空=按协议推导
	AllowPrivate     bool   `json:"allowPrivate"`     // 允许回环/私网地址（本地引擎）
	ResponsesCapable bool   `json:"responsesCapable"` // 是否建议提供 Responses 协议选项
	Note             string `json:"note"`             // 表单提示文案
}

// vendors 厂商目录。协议默认 openai-chat（兼容面最广）；anthropic 固定 Messages。
var vendors = []VendorInfo{
	{Vendor: VendorOpenAI, Label: "OpenAI（ChatGPT）", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://api.openai.com/v1", ResponsesCapable: true,
		Note: "o 系与 gpt-5 系模型不接受 temperature，助手会自动省略"},
	{Vendor: VendorGemini, Label: "Google Gemini", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", ResponsesCapable: true,
		Note: "走 Google 的 OpenAI 兼容层，API Key 即 Bearer"},
	{Vendor: VendorAnthropic, Label: "Anthropic Claude", Protocol: ProtocolAnthropic,
		BaseURL: "https://api.anthropic.com",
		Note:    "固定 Messages 协议；max_tokens 必填，默认 16384"},
	{Vendor: VendorMeta, Label: "Meta（Llama）", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://api.meta.ai/v1",
		Note:    "托管在 Groq/Together/OpenRouter 时请选自定义并填对应网关地址"},
	{Vendor: VendorGrok, Label: "xAI Grok", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://api.x.ai/v1", ResponsesCapable: true,
		Note: "推理模型返回 reasoning 分片"},
	{Vendor: VendorGLM, Label: "智谱 GLM", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://open.bigmodel.cn/api/paas/v4",
		Note:    "另有 Anthropic 兼容端点 /api/anthropic，可新建服务商切换协议"},
	{Vendor: VendorDeepSeek, Label: "DeepSeek", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://api.deepseek.com",
		Note:    "官方 Base URL 不带 /v1（/v1 亦兼容）；reasoner 不接受 temperature"},
	{Vendor: VendorDoubao, Label: "豆包（火山方舟）", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://ark.cn-beijing.volces.com/api/v3",
		Note:    "官方支持 GET /models 列出基础模型；推理接入点（ep-xxxx）请手动添加"},
	{Vendor: VendorQwen, Label: "通义千问（百炼）", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1",
		Note:    "国际站 Base URL 不同，请按账号所在站点修改"},
	{Vendor: VendorKimi, Label: "Moonshot Kimi", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://api.moonshot.cn/v1"},
	{Vendor: VendorMiniMax, Label: "MiniMax", Protocol: ProtocolOpenAIChat,
		BaseURL: "https://api.minimaxi.com/v1",
		Note:    "海外站为 api.minimax.io"},
	{Vendor: VendorOllama, Label: "Ollama 本地", Protocol: ProtocolOpenAIChat,
		BaseURL: "http://127.0.0.1:11434/v1", AllowPrivate: true,
		Note: "本地引擎，API Key 可留空；允许回环地址"},
	{Vendor: VendorVLLM, Label: "vLLM 自建", Protocol: ProtocolOpenAIChat,
		BaseURL: "http://127.0.0.1:8000/v1", AllowPrivate: true,
		Note: "模型名以 --served-model-name 为准"},
	{Vendor: VendorCustom, Label: "自定义 / 中转网关", Protocol: ProtocolOpenAIChat,
		ResponsesCapable: true,
		Note:             "One-API / LiteLLM / OpenRouter 等任意 OpenAI 兼容端点"},
}

// Vendors 返回全部厂商目录（顺序即前端下拉顺序）。
func Vendors() []VendorInfo {
	out := make([]VendorInfo, len(vendors))
	copy(out, vendors)
	return out
}

// Vendor 按标识查目录条目。
func Vendor(v string) (VendorInfo, bool) {
	for _, info := range vendors {
		if info.Vendor == v {
			return info, true
		}
	}
	return VendorInfo{}, false
}

// StrictTemperature 判断该厂商/模型是否不接受 temperature（goai 会省略该参数）。
// 命中规则：OpenAI o 系 / gpt-5 系、DeepSeek reasoner、Grok 推理型号。
func StrictTemperature(vendor, modelID string) bool {
	m := lower(modelID)
	switch vendor {
	case VendorOpenAI:
		return hasPrefix(m, "o") || hasPrefix(m, "gpt-5") || contains(m, "codex")
	case VendorDeepSeek:
		return contains(m, "reasoner")
	case VendorGrok:
		return contains(m, "reasoning")
	}
	return false
}
