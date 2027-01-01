# goai 选型分析：GoWAF 大模型接入层是否复用 zendev-sh/goai

| 项目 | 内容 |
| --- | --- |
| 文档版本 | v1.0（2026-12-29） |
| 评估对象 | https://github.com/zendev-sh/goai ，实测版本 **v0.11.0**（tag，2026-11 后最新），MIT |
| 评估方式 | 全量 README/go.mod 源码审读 + 模块代理拉取源码 + 本地 httptest E2E 实测（6 项测试全过） |
| 结论 | **引入**，作为 `internal/llm` 的执行引擎；自研代码收缩为「适配器 + 策略 + 持久化」 |
| 关联文档 | 《大模型接入与AI安全助手-开发方案.md》v1.0 → 本文为其 v1.1 修订依据 |

---

## 0. 结论速览

| 能力域 | goai 提供度 | 决策 |
| --- | --- | --- |
| 三协议请求/响应/流式 | ✅ 全覆盖（OpenAI Chat+Responses、Anthropic Messages、25+ 厂商） | **采用**，替换自研三适配器 |
| 工具循环（function calling 多步） | ✅ `WithTools + WithMaxSteps` 自动循环，支持并行/串行 | **采用**，替换自研循环 |
| 工具执行门禁 | ✅ `WithOnBeforeToolExecute` 可 Skip 并注入替代结果，可改写 Input/Ctx | **采用**，承载风险分级×自主等级策略 |
| 输出脱敏/截断 | ✅ `WithOnAfterToolExecute` 可改写送回模型的 Output | **采用**，承载 mask_sensitive |
| 用量统计 | ✅ `FinishInfo.TotalUsage` 逐步聚合（in/out/cached） | **采用**作为数据源；落库仍自研 |
| 重试与错误 | ✅ 429/5xx 指数退避、Retry-After、`APIError{StatusCode,IsRetryable}`、`ContextOverflowError` | **采用**；错误码映射层保留（薄） |
| 结构化输出 | ✅ `GenerateObject[T]` 泛型 + `WithExplicitSchema`（评估 JSON） | **采用** |
| MCP | ⚠️ 仅 **client**（stdio/HTTP/SSE/OAuth），无 server | server 继续自研（`gowaf mcp`）；client 留作后续「接外部 MCP」可选能力 |
| 模型列表刷新 | ❌ 无 ListModels | **自研保留**（图 1「刷新模型」，按协议 GET /models 即可） |
| 厂商目录默认值 | ❌ 无（按模型 ID + BaseURL 构造） | **自研保留**（catalog.go 不变） |
| 密钥加密/掩码 | ❌ 不涉及 | **自研保留**（crypto.go） |
| 预算/熔断/并发闸 | ❌ 只有重试，无熔断与预算 | **自研保留**（在适配器外围包一层） |
| 会话持久化/审计 | ❌ 不涉及 | **自研保留** |

**依赖代价**（实测 v0.11.0 go.mod）：`golang.org/x/oauth2`（TokenSource 用，纯 Go）+ 间接 `cloud.google.com/go/compute/metadata`；README 所列 `coder/websocket`（realtime 语音）在 v0.11.0 **不存在**，不进二进制。无 CGO、无重 SDK，符合 GoWAF `CGO_ENABLED=0` 单二进制约束。要求 Go ≥ 1.25，GoWAF 当前 go 1.27.3 ✅。

---

## 1. 项目基本面

| 维度 | 事实 |
| --- | --- |
| 定位 | 「Vercel AI SDK 的 Go 版」：统一 API 跨 25+ 提供商；stdlib 为主，仅 oauth2/websocket（v0.11.0 实测仅 oauth2） |
| 许可 | MIT，可商用嵌入 |
| 版本 | v0.11.0；pre-1.0，README 自述 v0.8.0 曾有 breaking change → 必须**锁死精确版本 + 适配器隔离** |
| 活跃度 | 2026-03 创建，2026-11-28 仍在推送；256 stars / 57 forks；非测试 Go 文件 114 个、测试文件 72 个（约 40% 测试占比，含 replay/golden） |
| 质量信号 | OpenAI/Anthropic/Google 等 provider 带 replay 消费者测试、协议一致性测试（phase_roundtrip、ordered_thinking）；错误分类、partial JSON、SSE 解析独立成包 |
| 遥测 | 无（grep telemetry/analytics/sentry 仅命中注释与无关示例） |

---

## 2. 实证结果（本机 go1.27.3 + goai v0.11.0，httptest 模拟三协议端点）

评估工程：`C:/GoWork/tmp/goaieval`（eval_test.go，6 个测试）。全部通过：

| # | 测试 | 验证点 | 结果 |
| --- | --- | --- | --- |
| 1 | TestChatCompletionsToolLoop | compat.Chat（自定义 BaseURL + Bearer）首轮返回 tool_calls → goai 自动执行工具 → 第二轮请求含 role=tool 消息 → 最终文本；`OnBeforeToolExecute` 拒绝 waf_ban_ip（Skip+合成 JSON 回喂模型），waf_events 执行 1 次、waf_ban_ip 0 次；`FinishInfo.TotalUsage` 跨步聚合 40/17 正确 | ✅ |
| 2 | TestResponsesProtocolSwitch | openai provider **默认走 /responses**；`ProviderOptions["useResponsesAPI"]=false` 精确切回 /chat/completions | ✅ |
| 3 | TestAnthropicToolLoop | anthropic.Chat（WithBaseURL 自定义端点可用）带 x-api-key/anthropic-version/max_tokens；tool_use→tool_result 往返；门禁同样生效 | ✅ |
| 4 | TestStreamText | compat SSE：`reasoning_content`→ChunkReasoning、`content`→ChunkText、finish 携带 usage；`stream.Result()` 取全量 | ✅（DeepSeek/GLM/Grok 推理模型通道可用） |
| 5 | TestGenerateObjectResponses | `GenerateObject[T]` + `WithExplicitSchema`：请求下发 text.format，响应解析进泛型结构体 | ✅（评估管线 JSON 输出） |
| 6 | TestOtherProvidersCompile | minimax/ollama/anthropic（GLM Anthropic 兼容端点）构造器编译可用 | ✅ |

关键源码核实结论：

- `goai.Tool{Name, Description, InputSchema json.RawMessage, Execute func(ctx, json.RawMessage) (string, error)}` —— 与 `waftools.Def.Handler`（json.RawMessage 进出）**签名同构**，转换是一行包装。
- `BeforeToolExecuteResult{Skip, Result, Error, Ctx, Input}` —— Skip 后 Result 直接作为工具输出发给模型：「denied/deferred 待审批」语义原生支持；`Input` 可改写=外发前脱敏的第二个挂点。
- `shouldUseResponsesAPI`：默认 true（对齐 Vercel），ProviderOptions 可覆盖 → GoWAF 的「请求协议」下拉可精确落地。
- `compat`：必填 WithBaseURL、**API Key 可空（Ollama 免鉴权不发送 Authorization）**、WithHeaders（厂商私有头）、WithHTTPClient（SSRF 守卫 + 代理注入口）、ToolCall 能力内置。
- anthropic `max_tokens` 默认 16384，经 `goai.WithMaxOutputTokens` 传入；`WithBaseURL/WithHeaders/WithHTTPClient` 齐备。
- 全库无 ListModels；无遥测回传。

---

## 3. 引入后的架构修订（相对原方案 v1.0）

### 3.1 internal/llm 收缩为适配器

```
删除（由 goai 承担）            保留（自研）
────────────────────────       ────────────────────────
openai_chat.go（适配器）   →    catalog.go       厂商默认值/图标/协议建议
openai_responses.go        →    models.go        刷新模型（GET /models 三协议小实现）
anthropic.go               →    crypto.go        AES-256-GCM 密钥
SSE 解析/重试/错误归一      →    client.go（瘦）  熔断/预算/并发闸/SSRF Transport/用量落库
工具循环状态机              →    types.go         llm.Error 错误码映射（APIError→Kind）
                                adapter.go（新） goai.Tool←→waftools.Def、模型构造、门禁/审计/脱敏钩子装配
```

原方案第 3 节的 Request/Response/StreamEvent 内部模型**降级为可选**：`internal/ai` 直接面向 goai 的 `GenerateText/StreamText/GenerateObject` 与 `provider.*` 类型编程，仅在需要 mock 的测试处保留窄接口 `type ChatFn func(ctx, model, opts...) (*goai.TextResult, error)`。

### 3.2 协议 → goai 构造器映射（图 2「请求协议」下拉的实现）

| 用户选择 | goai 构造 | 备注 |
| --- | --- | --- |
| Chat Completions（默认） | `compat.Chat(id, WithBaseURL, WithAPIKey, WithHeaders, WithHTTPClient)` | 统一走 compat：DeepSeek/千问/Kimi/GLM(v4)/豆包/Grok/Gemini(OpenAI 兼容层)/MiniMax/OpenAI 本尊/One-API 中转全覆盖；OpenAI 也可用 `openai.Chat + useResponsesAPI=false` |
| Responses | `openai.Chat(id, WithBaseURL, WithAPIKey, ...)` | 默认即 Responses；第三方兼容端点不支持时由 `test` 按钮暴露 |
| Anthropic Messages | `anthropic.Chat(id, WithBaseURL, WithAPIKey)` | api.anthropic.com 与 GLM `open.bigmodel.cn/api/anthropic` 兼容端点同构 |
| Ollama / vLLM | `compat.Chat`（Key 留空）或专用 `ollama.Chat`/`vllm.Chat` | 专用包带 think 模式，非必需 |

SSRF 守卫实现点：三个构造器都收 `WithHTTPClient` —— 在 client.go 里构建统一的 `*http.Client`（私网/元数据拦截 Transport + 可选 socks5/http 代理 + 不跟随重定向），一次注入全局生效。

### 3.3 waftools → goai 桥（adapter.go 核心，约 80 行）

```go
func toGoaiTools(reg *waftools.Registry, env waftools.Env, pol policy) []goai.Tool {
	for _, def := range reg.List() {
		tools = append(tools, goai.Tool{
			Name: def.Name, Description: def.Description, InputSchema: def.InputSchema,
			Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
				data, err := def.Handler(ctx, env, raw)   // 复用现有实现
				return string(data), err
			},
		})
	}
}

// 门禁：以唯一 OnBeforeToolExecute 实现 Decide(autonomy, risk)
goai.WithOnBeforeToolExecute(func(i goai.BeforeToolExecuteInfo) goai.BeforeToolExecuteResult {
	def, _ := reg.Lookup(i.ToolName)
	switch pol.Decide(def.Risk) {
	case policy.Denied:
		return goai.BeforeToolExecuteResult{Skip: true, Result: `{"status":"denied",...}`}
	case policy.Deferred:
		return goai.BeforeToolExecuteResult{Skip: true, Result: `{"status":"deferred",...}`} // 同时生成待审批卡片
	default:
		return goai.BeforeToolExecuteResult{Input: maskArgs(i.Input)} // 外发前脱敏
	}
}),
// 审计：WithOnToolCallStart/WithOnToolCall → ai_tool_calls
// 送回模型前脱敏/截断：WithOnAfterToolExecute（Output ≤16KB，命中 secret 正则替换 ***）
// 预算/步数：WithMaxSteps(ai.max_steps)；OnFinish{StepsExhausted,TotalUsage} → 用量落库与上限提示
// 重试观察：WithRetryObserver → [ai] 日志
```

### 3.4 与 MCP 的关系（修正原方案表述）

- goai `mcp` 包是**纯客户端**（stdio/Streamable HTTP/SSE + OAuth 2.1/PKCE），不能替代 `gowaf mcp` 服务端。
- 原 P1「stdio 传输引用 waftools」结论不变；`mcp.ConvertTools` 启发了一个更优路径：**未来**若要「GoWAF 助手接入外部 MCP server」（如 Everything/GitHub/fileserver），可直接 `mcp.NewClient + ConvertTools` 把外部工具混入 `WithTools`——列为 P4 可选项，不在本期范围。

---

## 4. 风险与对策

| 风险 | 证据 | 对策 |
| --- | --- | --- |
| pre-1.0 breaking change（v0.8.0 曾破坏性变更；README 描述领先于 v0.11.0，如 realtime/websocket） | go.mod 对比 | 锁 `v0.11.0` 精确版本；goai 只在 `internal/llm/adapter.go` 与 `client.go` 两处被 import（编译隔离）；把本次 6 项 E2E 移植为 `internal/llm` 回归测试，升级先跑 |
| 第三方兼容端点行为差异（豆包 reasoning 接入点、千问 enable_thinking、GLM 温度敏感） | 厂商文档 | 厂商私有参数统一走 `WithProviderOptions`（goai 已做 JSON 可序列化校验）；目录里 per-vendor `strict_temperature` 等标记照旧生效 |
| Responses 协议默认开启对兼容端点误伤 | shouldUseResponsesAPI 源码 | 仅当用户显式选「Responses」才用 openai provider；其余一律 compat（永不发 /responses） |
| goai 并行执行工具（默认并行） | generate.go executeToolsParallel | 写类工具需串行 → 全局 `WithSequentialToolExecution()`（写操作本就应逐个过闸） |
| 未知工具调用 | ErrUnknownTool | goai 对未知工具直接报错回模型；注册表先 `Lookup` 再注册，不存在该路径；审计兜底 |
| 供应链 | 依赖树极小（oauth2 + metadata） | go.sum 锁定；可选 `go mod vendor` 入库 |

---

## 5. go.mod 影响与实施清单

```
$ go get github.com/zendev-sh/goai@v0.11.0
新增依赖：github.com/zendev-sh/goai v0.11.0
         golang.org/x/oauth2 v0.36.0（goai 带入）
         cloud.google.com/go/compute/metadata v0.3.0（间接）
```

实施顺序调整（原 P0 第 2-3 天的三适配器编写 → 替换为）：

1. `go get` + `internal/llm/adapter.go`（构造器映射 + 钩子装配，见 3.2/3.3）—— 1 d；
2. `models.go` 三协议刷新模型（GET /models、/v1/models、Gemini OpenAI 层同 /models）—— 0.5 d；
3. 把评估工程 6 项测试移植进 `internal/llm/*_test.go` 作回归基线 —— 0.5 d；
4. `client.go` 瘦身：只留熔断/预算/SSRF Transport/用量落库 —— 1 d；
5. P0 后续（handler/前端）不变，总工期不变（腾出的 2 d 投给 P3 自动接管的灰度观察）。

---

## 6. 明确不引入 goai 的部分（防重复建设清单的反向清单）

| goai 能力 | 不引入原因 |
| --- | --- |
| `GenerateImage/GenerateVideo/Realtime` | WAF 助手无用武之地（v0.11.0 亦无 realtime） |
| `Embed/EmbedMany` | 本期无语义检索/聚类需求；若后续做「历史事件向量化」，直接用同一引擎，零额外成本 |
| `mcp` client + OAuth | 本期不接外部 MCP server；列 P4 可选 |
| `observability/langfuse`、`otel` 子模块 | GoWAF 已有 Prometheus 体系，指标自采（OnFinish/OnToolCall 足够） |
| `zenflow`（多智能体编排） | 单助手 + 工具循环已覆盖需求 |

---

## 7. 最终结论

**引入 goai v0.11.0 作为 internal/llm 引擎**：它把原方案里最容易漂移、最不值得自研的部分（三协议 wire 格式、SSE 解析、工具循环、重试、错误分类、结构化输出）整体拿下，且依赖面干净、测试基建完善；GoWAF 保留全部「安全语义」代码（门禁策略、脱敏、审计、预算、密钥、目录、模型刷新、MCP server）。自研 ↔ 引入边界清晰：**协议与循环交给 goai，策略与数据留在 GoWAF**。
