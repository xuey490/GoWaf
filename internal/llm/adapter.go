package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/provider"
	"github.com/zendev-sh/goai/provider/anthropic"
	"github.com/zendev-sh/goai/provider/compat"
	"github.com/zendev-sh/goai/provider/openai"

	"gowaf/internal/store/model"
)

// ModelInfo 模型列表条目。
type ModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// 错误类别（llm.Error.Kind 取值），由 MapError 从 goai 类型错误归一而来。
const (
	ErrAuth          = "auth"
	ErrNotFound      = "not_found"
	ErrRateLimit     = "rate_limit"
	ErrOverloaded    = "overloaded"
	ErrContextLength = "context_length"
	ErrContentFilter = "content_filter"
	ErrTimeout       = "timeout"
	ErrNetwork       = "network"
	ErrBadRequest    = "bad_request"
	ErrServer        = "server"
)

// Error 是归一后的厂商错误：Kind 用于前端文案与重试决策，Status 原样保留。
type Error struct {
	Kind      string `json:"kind"`
	Status    int    `json:"status,omitempty"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func (e *Error) Error() string { return e.Message }

// MapError 把 goai/网络错误归一为 *Error。
func MapError(err error) *Error {
	if err == nil {
		return nil
	}
	var apiErr *goai.APIError
	if errors.As(err, &apiErr) {
		return &Error{Kind: kindOfStatus(apiErr.StatusCode), Status: apiErr.StatusCode,
			Message: strings.TrimSpace(apiErr.Message), Retryable: apiErr.IsRetryable}
	}
	var overflow *goai.ContextOverflowError
	if errors.As(err, &overflow) {
		return &Error{Kind: ErrContextLength, Message: "提示超出模型上下文窗口"}
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Kind: ErrTimeout, Message: "调用已取消"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: ErrTimeout, Message: "模型调用超时：可在『AI 设置』调大超时时间（ai.timeout_s）后重试"}
	}
	msg := err.Error()
	return &Error{Kind: ErrNetwork, Message: msg}
}

// kindOfStatus 把 HTTP 状态码映射为错误类别。
func kindOfStatus(status int) string {
	switch {
	case status == 401 || status == 403:
		return ErrAuth
	case status == 404:
		return ErrNotFound
	case status == 429:
		return ErrRateLimit
	case status == 529:
		return ErrOverloaded
	case status >= 500:
		return ErrServer
	case status >= 400:
		return ErrBadRequest
	}
	return ErrServer
}

// Adapter 把 ai_providers 行加工成 goai 语言模型。
type Adapter struct {
	Crypto *Crypto // 进程级主密钥
}

// NewAdapter 构造适配器。
func NewAdapter(c *Crypto) *Adapter { return &Adapter{Crypto: c} }

// KeyFor 解密服务商行上的 API Key。AAD 使用行 ID，密文不可跨行复用。
// 返回 (string, error)：明文密钥（未配置时为空串）；解密失败返回错误。
func (a *Adapter) KeyFor(p *model.AIProvider) (string, error) {
	if p.APIKeyEnc == "" {
		return "", nil
	}
	return a.Crypto.Decrypt(p.APIKeyEnc, aadFor(p))
}

// aadFor 生成加密附加认证数据。
func aadFor(p *model.AIProvider) string { return fmt.Sprintf("provider|%d|%s", p.ID, p.KeyID) }

// Headers 解析 extra_headers JSON（厂商私有头，如 OpenRouter 的 HTTP-Referer）。
func (a *Adapter) Headers(p *model.AIProvider) map[string]string {
	if strings.TrimSpace(p.ExtraHeaders) == "" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(p.ExtraHeaders), &m); err != nil || len(m) == 0 {
		return nil
	}
	return m
}

// LanguageModel 按服务商行构造可调用的模型实例。
// 参数 p：服务商行；参数 modelID：模型 ID；参数 hc：出站 HTTP 客户端
// （由调用方经 BuildHTTPClient 构造，携带 SSRF 守卫与代理）。
// 返回 (provider.LanguageModel, error)：协议未知时返回错误。
func (a *Adapter) LanguageModel(p *model.AIProvider, modelID string, hc *http.Client) (provider.LanguageModel, error) {
	key, err := a.KeyFor(p)
	if err != nil {
		return nil, err
	}
	headers := a.Headers(p)
	switch p.Protocol {
	case ProtocolOpenAIChat:
		opts := []compat.Option{
			compat.WithBaseURL(p.BaseURL),
			compat.WithProviderID(p.Vendor),
			compat.WithHTTPClient(hc),
		}
		if key != "" {
			opts = append(opts, compat.WithAPIKey(key))
		}
		if len(headers) > 0 {
			opts = append(opts, compat.WithHeaders(headers))
		}
		return compat.Chat(modelID, opts...), nil
	case ProtocolOpenAIResponses:
		opts := []openai.Option{
			openai.WithBaseURL(p.BaseURL),
			openai.WithHTTPClient(hc),
		}
		if key != "" {
			opts = append(opts, openai.WithAPIKey(key))
		}
		if len(headers) > 0 {
			opts = append(opts, openai.WithHeaders(headers))
		}
		return openai.Chat(modelID, opts...), nil
	case ProtocolAnthropic:
		opts := []anthropic.Option{
			anthropic.WithBaseURL(p.BaseURL),
			anthropic.WithHTTPClient(hc),
		}
		if key != "" {
			opts = append(opts, anthropic.WithAPIKey(key))
		}
		if len(headers) > 0 {
			opts = append(opts, anthropic.WithHeaders(headers))
		}
		return anthropic.Chat(modelID, opts...), nil
	}
	return nil, fmt.Errorf("未知请求协议 %q", p.Protocol)
}

// ModelsURL 推导模型列表地址：优先服务商显式配置，否则按协议拼接。
func ModelsURL(p *model.AIProvider) string {
	if s := strings.TrimSpace(p.ModelsURL); s != "" {
		return strings.TrimRight(s, "/")
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if p.Protocol == ProtocolAnthropic {
		// Anthropic 官方 base 不带 /v1；兼容端点（如 GLM 的 /api/anthropic）同样追加 /v1/models
		return base + "/v1/models"
	}
	return base + "/models"
}

// ListModels 拉取服务商可用模型列表（「刷新模型」数据源）。goai 未提供该
// 能力，这里按协议直接请求：OpenAI 系 GET {base}/models；Anthropic 系
// GET {base}/v1/models 并跟随 has_more 分页。
func ListModels(ctx context.Context, p *model.AIProvider, a *Adapter, hc *http.Client) ([]ModelInfo, error) {
	key, err := a.KeyFor(p)
	if err != nil {
		return nil, err
	}
	u := ModelsURL(p)
	var out []ModelInfo
	after := ""
	for page := 0; page < 10; page++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if p.Protocol == ProtocolAnthropic {
			req.Header.Set("x-api-key", key)
			req.Header.Set("anthropic-version", "2023-06-01")
			if after != "" {
				q := req.URL.Query()
				q.Set("after_id", after)
				req.URL.RawQuery = q.Encode()
			}
		} else if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		for k, v := range a.Headers(p) {
			req.Header.Set(k, v)
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, MapError(err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, &Error{Kind: kindOfStatus(resp.StatusCode), Status: resp.StatusCode,
				Message: fmt.Sprintf("拉取模型列表失败: HTTP %d %s", resp.StatusCode, truncate(string(body), 200))}
		}
		if p.Protocol == ProtocolAnthropic {
			var pageResp struct {
				Data []struct {
					ID          string `json:"id"`
					DisplayName string `json:"display_name"`
				} `json:"data"`
				HasMore bool   `json:"has_more"`
				LastID  string `json:"last_id"`
			}
			if err := json.Unmarshal(body, &pageResp); err != nil {
				return nil, fmt.Errorf("解析模型列表失败: %w", err)
			}
			for _, m := range pageResp.Data {
				out = append(out, ModelInfo{ID: m.ID, DisplayName: m.DisplayName})
			}
			if !pageResp.HasMore || pageResp.LastID == "" {
				break
			}
			after = pageResp.LastID
		} else {
			var listResp struct {
				Data []struct {
					ID          string `json:"id"`
					DisplayName string `json:"name"`
				} `json:"data"`
			}
			if err := json.Unmarshal(body, &listResp); err != nil {
				return nil, fmt.Errorf("解析模型列表失败: %w", err)
			}
			for _, m := range listResp.Data {
				out = append(out, ModelInfo{ID: m.ID, DisplayName: m.DisplayName})
			}
			break
		}
	}
	return out, nil
}

// TestChat 对指定模型发一条极短对话做连通性验证（服务商/模型的「测试」按钮）。
// 返回 (延迟毫秒, 错误)。temperature 按 StrictTemperature 省略。
func TestChat(ctx context.Context, lm provider.LanguageModel, vendor, modelID string, timeout time.Duration) (int64, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	opts := []goai.Option{
		goai.WithPrompt("ping"),
		goai.WithMaxOutputTokens(8),
		goai.WithTimeout(timeout),
		goai.WithMaxRetries(0),
	}
	if !StrictTemperature(vendor, modelID) {
		opts = append(opts, goai.WithTemperature(0))
	}
	res, err := goai.GenerateText(ctx, lm, opts...)
	if err != nil {
		return time.Since(start).Milliseconds(), MapError(err)
	}
	_ = res
	return time.Since(start).Milliseconds(), nil
}

// truncate 截断文本便于放进错误信息。
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
