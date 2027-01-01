package llm

// 请求协议常量（ai_providers.protocol 取值）。与前端「请求协议」下拉一一对应。
const (
	ProtocolOpenAIChat      = "openai-chat"      // POST {base}/chat/completions
	ProtocolOpenAIResponses = "openai-responses" // POST {base}/responses
	ProtocolAnthropic       = "anthropic"        // POST {base}/v1/messages
)
