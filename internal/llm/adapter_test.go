package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zendev-sh/goai"
	"github.com/zendev-sh/goai/provider"
	"gowaf/internal/store/model"
)

// newTestProvider 构造测试服务商行（本地 httptest 端点，密钥未配置）。
func newTestProvider(proto, baseURL string) *model.AIProvider {
	return &model.AIProvider{
		ID: 1, Vendor: "deepseek", Protocol: proto, BaseURL: baseURL,
		Enabled: 1, KeyID: "v1",
	}
}

func TestChatCompletionsToolLoopWithGate(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			fmt.Fprint(w, `{"id":"c1","choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"t1","type":"function","function":{"name":"probe","arguments":"{\"q\":\"x\"}"}},{"id":"t2","type":"function","function":{"name":"waf_ban_ip","arguments":"{\"ip\":\"1.2.3.4\",\"ttl\":\"600\"}"}}]}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
		} else {
			fmt.Fprint(w, `{"id":"c2","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"done"}}],"usage":{"prompt_tokens":8,"completion_tokens":1}}`)
		}
	}))
	defer srv.Close()

	a := NewAdapter(mustCrypto(t))
	lm, err := a.LanguageModel(newTestProvider(ProtocolOpenAIChat, srv.URL+"/v1"), "deepseek-chat", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	var denied atomic.Bool
	tool := goai.Tool{
		Name: "probe", Description: "probe",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`),
		Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
			return `{"ok":true}`, nil
		},
	}
	banTool := goai.Tool{
		Name: "waf_ban_ip", Description: "ban",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"ip":{"type":"string"},"ttl":{"type":"integer"}}}`),
		Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
			return `{"ok":true}`, nil
		},
	}
	var executed int
	res, err := goai.GenerateText(context.Background(), lm,
		goai.WithPrompt("查询并封禁"),
		goai.WithTools(tool, banTool),
		goai.WithMaxSteps(4),
		goai.WithOnBeforeToolExecute(func(info goai.BeforeToolExecuteInfo) goai.BeforeToolExecuteResult {
			if info.ToolName == "waf_ban_ip" {
				denied.Store(true)
				return goai.BeforeToolExecuteResult{Skip: true, Result: `{"status":"deferred"}`}
			}
			executed++
			return goai.BeforeToolExecuteResult{}
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if executed != 1 || !denied.Load() {
		t.Fatalf("executed=%d denied=%v", executed, denied.Load())
	}
	if res.Text != "done" {
		t.Fatalf("text=%q", res.Text)
	}
	if res.TotalUsage.InputTokens != 11 {
		t.Fatalf("usage=%+v", res.TotalUsage)
	}
}

func TestResponsesVsChatSwitch(t *testing.T) {
	var responses, chat atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/responses") {
			responses.Add(1)
			fmt.Fprint(w, `{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"via-responses"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`)
		} else {
			chat.Add(1)
			fmt.Fprint(w, `{"id":"c","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"via-chat"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		}
	}))
	defer srv.Close()

	a := NewAdapter(mustCrypto(t))
	p := newTestProvider(ProtocolOpenAIResponses, srv.URL)
	enc, _ := a.Crypto.Encrypt("sk-test", aadFor(p))
	p.APIKeyEnc = enc
	lm, err := a.LanguageModel(p, "gpt-5", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	r1, err := goai.GenerateText(context.Background(), lm, goai.WithPrompt("hi"))
	if err != nil {
		t.Fatalf("responses 默认: %v", err)
	}
	if r1.Text != "via-responses" {
		t.Fatalf("responses 默认: %v %q", err, r1.Text)
	}
	r2, err := goai.GenerateText(context.Background(), lm,
		goai.WithPrompt("hi"), goai.WithProviderOptions(map[string]any{"useResponsesAPI": false}))
	if err != nil {
		t.Fatalf("chat 回退: %v", err)
	}
	if r2.Text != "via-chat" {
		t.Fatalf("chat 回退: %v %q", err, r2.Text)
	}
	if responses.Load() != 1 || chat.Load() != 1 {
		t.Fatal("协议切换计数异常")
	}
}

func TestAnthropicToolLoop(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "" {
			t.Fatal("缺少 x-api-key")
		}
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			fmt.Fprint(w, `{"id":"m1","type":"message","role":"assistant","stop_reason":"tool_use","content":[{"type":"tool_use","id":"tu1","name":"probe","input":{"q":"x"}}],"usage":{"input_tokens":3,"output_tokens":2}}`)
		} else {
			fmt.Fprint(w, `{"id":"m2","type":"message","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"anthropic-done"}],"usage":{"input_tokens":6,"output_tokens":2}}`)
		}
	}))
	defer srv.Close()

	a := NewAdapter(mustCrypto(t))
	p := newTestProvider(ProtocolAnthropic, srv.URL)
	p.Vendor = "anthropic"
	encA, _ := a.Crypto.Encrypt("ak-test", aadFor(p))
	p.APIKeyEnc = encA
	lm, err := a.LanguageModel(p, "claude-sonnet-4-5", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	tool := goai.Tool{
		Name:        "probe",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`),
		Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
			return `"ok"`, nil
		},
	}
	res, err := goai.GenerateText(context.Background(), lm,
		goai.WithPrompt("查"), goai.WithTools(tool), goai.WithMaxSteps(4),
		goai.WithMaxOutputTokens(512))
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "anthropic-done" {
		t.Fatalf("text=%q", res.Text)
	}
}

func TestStreamReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		fmt.Fprint(w, "data: {\"id\":\"s1\",\"choices\":[{\"delta\":{\"reasoning_content\":\"think\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"s2\",\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"s3\",\"choices\":[{\"finish_reason\":\"stop\",\"delta\":{}}],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	a := NewAdapter(mustCrypto(t))
	lm, err := a.LanguageModel(newTestProvider(ProtocolOpenAIChat, srv.URL+"/v1"), "deepseek-reasoner", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	stream, err := goai.StreamText(context.Background(), lm, goai.WithPrompt("q"))
	if err != nil {
		t.Fatal(err)
	}
	var sawReasoning bool
	var text strings.Builder
	for chunk := range stream.Stream() {
		switch chunk.Type {
		case provider.ChunkReasoning:
			sawReasoning = true
		case provider.ChunkText:
			text.WriteString(chunk.Text)
		}
	}
	if err := stream.Err(); err != nil {
		t.Fatal(err)
	}
	if !sawReasoning || text.String() != "hello" {
		t.Fatalf("reasoning=%v text=%q", sawReasoning, text.String())
	}
}

func TestListModelsOpenAI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"deepseek-chat"},{"id":"deepseek-reasoner"}]}`)
	}))
	defer srv.Close()

	a := NewAdapter(mustCrypto(t))
	hc := &http.Client{Timeout: 5 * time.Second}
	list, err := ListModels(context.Background(), newTestProvider(ProtocolOpenAIChat, srv.URL+"/v1"), a, hc)
	if err != nil || len(list) != 2 {
		t.Fatalf("list=%v err=%v", list, err)
	}
}

func TestStrictTemperature(t *testing.T) {
	cases := []struct {
		vendor, model string
		want          bool
	}{
		{"openai", "o3", true},
		{"openai", "gpt-5-mini", true},
		{"openai", "gpt-4o", false},
		{"deepseek", "deepseek-reasoner", true},
		{"deepseek", "deepseek-chat", false},
	}
	for _, c := range cases {
		if got := StrictTemperature(c.vendor, c.model); got != c.want {
			t.Fatalf("%s/%s got=%v", c.vendor, c.model, got)
		}
	}
}
