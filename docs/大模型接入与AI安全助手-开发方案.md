# GoWAF 大模型接入与 AI 安全助手 · 开发方案

**多厂商多协议模型接入 + 内置 MCP 工具集（入侵事件评估 / 规则优化 / 自动接管封禁）**

| 项目 | 内容 |
| --- | --- |
| 文档版本 | **v1.2**（2026-12-29 实施状态核验；v1.1 引入 goai 引擎，详见《大模型接入-goai选型分析.md》） |
| 代码基线 | `F:\waf` main 分支（GoWAF，`gowaf` module，Go 1.27） |
| 目标读者 | 后端 / 前端开发者本人（单人全栈实施） |
| 后端落点 | 新增 `internal/llm`、`internal/ai`、`internal/waftools`；扩展 `internal/mcp`、`internal/admin`、`internal/store`、`internal/runtime` |
| 前端落点 | `Frontend/src/views/waf/ai-providers`、`ai-assistant`、`ai-proposals`；`src/api/waf/ai.ts`；路由 `modules/waf.ts`；中英文案同步 |
| 实施周期 | 约 22 个工作日（5 个阶段，含灰度观察） |

**v1.1 修订要点**（2026-12-29）

1. `internal/llm` 不再自研三协议适配器，改为封装开源引擎 **goai v0.11.0**（github.com/zendev-sh/goai，MIT）：Chat Completions→`compat.Chat`、Responses→`openai.Chat`（默认 Responses，`useResponsesAPI:false` 切回）、Anthropic Messages→`anthropic.Chat`；
2. 工具循环改用 `goai.WithTools + WithMaxSteps`；风险门禁/脱敏/审计分别落在 `WithOnBeforeToolExecute`（Skip+合成结果=denied/deferred）、`WithOnAfterToolExecute`（Output 截断脱敏）、`WithOnToolCallStart/OnToolCall`（审计）、`OnFinish.TotalUsage`（用量落库）；
3. 自研保留：厂商目录、刷新模型（goai 无 ListModels）、AES-256-GCM 密钥、预算/熔断/SSRF Transport、`gowaf mcp` stdio 服务端（goai 仅有 client）；
4. 依赖增量：goai + golang.org/x/oauth2（纯 Go，无 CGO）；锁精确版本，adapter 隔离 + 6 项 E2E 回归（选型分析 §2）。

**v1.2 实施状态**（2026-12-29 实施后逐项核验，标记口径见 §14 状态列）

| 状态 | 含义 | 数量 |
| --- | --- | --- |
| 🟢 | 完成（有实测证据） | 14 |
| 🟡 | 部分完成（主体落地，残留增强项） | 4 |
| ⬜ | 未开始 | 1 |

核验证据（2026-12-29 实测）：后端 `go build ./...` 0 错、`go vet ./internal/...` 0 错、store/handler/llm/ai/waftools/mcp/edge 测试全绿（含 `013_ai.sql` 迁移实跑与三协议 httptest E2E）；前端 `vue-tsc --noEmit` 0 error、check-sfc 231 个 SFC 通过、check-i18n 中英齐平、audit-migration 通过。

**第二批次收尾**（2026-12-29 晚）：R1 stdio MCP 直通扩容（waf_exceptions/waf_sites/ai_assess_event/ai_assessments_list/ai_proposals_list）、R5 规则体检（零命中停用 + 高噪降分 → `POST /api/ai/ruleopt/analyze` + disable/modify 建议）、R7 服务商熔断器、R2 前端 SSE 流式对话、R3 事件页 AI 评估卡、R4 建议 diff 视图、R6 封禁页 source=ai 筛选、D10 工具门禁卡片、R8 使用指南与 CHANGELOG——🟡 项已全部关闭，仅 D19 灰度 ⬜ 留待部署执行。

---

## 目录

- [0. 方案速览](#0-方案速览)
- [1. 现状与接入点](#1-现状与接入点)
- [2. 总体架构](#2-总体架构)
- [3. LLM 接入层 internal/llm](#3-llm-接入层-internalllm)
- [4. 数据模型](#4-数据模型)
- [5. 管理 API 设计](#5-管理-api-设计)
- [6. 前端设计](#6-前端设计)
- [7. 助手行为与自主等级](#7-助手行为与自主等级)
- [8. 内置 MCP 工具集](#8-内置-mcp-工具集)
- [9. 三大 AI 能力](#9-三大-ai-能力)
- [10. 可观测性](#10-可观测性)
- [11. 性能与容量](#11-性能与容量)
- [12. 安全设计](#12-安全设计)
- [13. 测试方案](#13-测试方案)
- [14. 迭代计划](#14-迭代计划)
- [15. 风险与对策](#15-风险与对策)
- [16. 附录](#16-附录)
- [结语](#结语)

---

## 0. 方案速览

### 0.1 要做的三件事

1. **模型接入**：服务商 → 模型两级管理（对应图 1/2/3）。请求协议支持 **OpenAI Chat Completions**、**OpenAI Responses**、**Anthropic Messages** 三种，覆盖 OpenAI、Google Gemini、Anthropic Claude、Meta（Llama/Muse）、xAI Grok、智谱 GLM、DeepSeek、豆包、通义千问、Kimi、MiniMax、Ollama、vLLM 自建以及任意 OpenAI 兼容中转。
2. **内置 MCP 工具**：GoWAF 把自身能力（事件、封禁、规则、例外、规则测试、评估）注册为工具，供两条传输复用：① 进程内 function calling（内置助手）；② 已有的 `gowaf mcp` stdio JSON-RPC 服务端（Claude 等外部客户端）。
3. **AI 安全能力**：入侵事件评估（单事件/批量）、规则优化（建议 → 审批 → 观察 → 晋级/回滚）、自动接管封禁（规则未覆盖的入侵行为由确定性异常信号产出候选 → 异步 AI 研判 → 按自主等级决定封禁）。

### 0.2 五条硬原则

| # | 原则 | 落实方式 |
| --- | --- | --- |
| 1 | **LLM 不进数据面热路径** | 数据面只在 `recordEvent` 末尾做一次非阻塞投递；研判、封禁、规则全部在异步 worker 里完成 |
| 2 | **LLM 不直接写规则/设置** | 只能产出「建议」（proposal），应用走现有 `RuleCreate/Update/Reload` 逻辑，默认观察模式（`mode=log`）后再晋级 |
| 3 | **一切动作经工具注册表** | 统一 `waftools.Registry`：名称、JSON Schema、风险等级、权限、处理函数；两条传输共享同一份定义 |
| 4 | **自主等级决定自动化上限** | 工具按 low/medium/high/critical 分级；当前等级以下自动执行，以上需审批；critical 永远人工 |
| 5 | **密钥不出后端** | API Key AES-256-GCM 落库，GET 永远只回掩码；事件外发前按 `ai.mask_sensitive` 脱敏 |

### 0.3 阶段一览

| 阶段 | 内容 | 工期 | 交付标志 | 状态 |
| --- | --- | --- | --- | --- |
| P0 接入底座 | `internal/llm` 三协议适配、厂商目录、密钥加密、服务商/模型 CRUD、连通性测试、图 1-3 页面 | 5 d | 面板可添加 13 类厂商、刷新/手填模型、测试连通 | 🟢 完成 |
| P1 助手与工具 | 工具注册表重构、function calling 循环、只读工具、助手对话页、助手行为设置 | 5 d | 对话内可查事件/封禁/规则并测试规则 | 🟢 完成 |
| P2 评估与规则优化 | 事件评估管线、评估卡、规则建议生命周期、审批/应用/回滚 UI | 5 d | 事件页一键评估；建议可审批并观察晋级 | 🟢 完成 |
| P3 自动接管 | 异常候选探测器、异步研判队列、自主等级策略、硬排除、预算与熔断 | 4 d | 规则未覆盖的扫描/探测被自动封禁并可追溯 | 🟢 完成（灰度观察 ⬜ 待部署） |
| P4 加固 | 注入防护、SSRF 守卫、指标、测试补齐、文档、i18n | 3 d | `go test ./...` 全绿，`vue-tsc` 0 error | 🟢 完成 |

---

## 1. 现状与接入点

以下均为仓库中已核实的事实，新代码直接挂到这些位置。

| 能力 | 位置 | 本方案如何使用 |
| --- | --- | --- |
| 控制面路由 | `internal/admin/router.go`：`/api`（JWT/Token + CSRF + DemoGuard + Audit + `RequirePerm`）、`/api/v1` 别名、SSE `/api/stream/events` | 新增 `/api/ai/*` 分组；写操作挂在 `w` 组，权限 `ai:manage` / `ai:operate` |
| 权限键 | `RequirePerm(o.Store, "ip:ban" / "rule:write" / "rule:delete" / "settings:write")`，角色种子在 `internal/store/seed.go` | 新增 `ai:manage`、`ai:operate` 两个权限键并写入角色种子 |
| 设置表 | `settings(key,value,version)` 键值 + 版本回滚；敏感键读取时替换为 `******` | 助手行为全部用 `ai.*` 键，天然纳入版本/回滚；不新增配置文件段 |
| 规则 | 表 `rules`（`model.Rule`）；`detect.Compile` → 原子快照；接口 `POST/PUT/PATCH /api/rules`、`/rules/reload`、`/rules/test`、`/rules/:id/samples`、`/rules/export` | 建议的落地目标；`rule_test` 与 `samples` 是建议验证与误报评估的核心工具 |
| 规则例外 | 表 `rule_exceptions`（site/rule_id/category/path_prefix/param） | 规则优化的「误报治理」出口：AI 可提议新增例外 |
| 封禁 | 表 `bans`（source: auto/manual/rule_ban/intel，scope，expires_at，released_at）；内存表 `RT.Bans.Ban/Unban`；白名单 `RT.IPList().IsWhitelisted`；自动封禁策略 `edge/ban_policy.go` | 新增 source=`ai`；封禁写入逻辑抽成共享服务供 AI worker 复用 |
| 事件 | 表 `events`（含 score/categories/rule_ids/ua/ja4/country）；异步落盘 `st.NewEventWriter(8192,200,1s)`；`rt.OnEvent` 钩子 | 新增 `rt.OnEventRecorded`（所有落库事件都触发，含 pass）供 AI 投递候选；非阻塞 |
| 计划任务 | `tasks.Runner` | 观察期审查由 AI worker 内置协程承担（功能等价 `ai_rule_review`） |
| 通知 | `notify.Event` → 邮件/Webhook/飞书/钉钉；`edge.notifyBan` | AI 自动封禁、高置信评估复用同一通道 |
| MCP 服务端 | `internal/mcp`：stdio JSON-RPC 2.0，`initialize/tools/list/tools/call/ping`，REST 直通工具，`gowaf mcp` 子命令 | 工具定义与 `waftools` 同名对齐；AI 查询/评估工具以 REST 直通透出 |
| API Token | 表 `api_tokens`（scopes read / read,write） | stdio MCP 与外部自动化继续用；进程内助手不经 HTTP |
| 前端 | Vue 3 + Vite + TS + naive-ui v2 + Pinia + vue-i18n | 新页面按同一套约定追加 |

---

## 2. 总体架构

```
┌──────────────────────────────── 控制面 :8899 ────────────────────────────────┐
│  Frontend (naive-ui)                                                      │
│   ai-providers(图1/2/3) · ai-assistant(对话+助手行为) · ai-proposals(审批) │
│        │ /api/ai/*                                                        │
│  ┌─────▼──────────────── internal/admin ───────────────────────────────┐   │
│  │ handler/ai.go  provider/model CRUD · test · chat(SSE) · assess ·    │   │
│  │                proposals approve/apply/rollback · settings          │   │
│  └─────┬──────────────────────────────────────────────────────────────┘   │
│        │                                                                 │
│  ┌─────▼───────────── internal/ai ───────────────┐   ┌───────────────┐   │
│  │ Assistant(agent loop)  Triage(评估)  RuleOpt  │◄──│ internal/llm  │   │
│  │ AutoBlock(自主策略)    Anomaly(候选)  Budget  │   │ 3 个协议适配器 │   │
│  └─────┬─────────────────────────────────────────┘   │ 目录/用量/熔断 │   │
│        │ 调用                                    └───────────────┘   │
│  ┌─────▼──────────── internal/waftools ────────────────────────────┐     │
│  │ Registry: name · schema · risk · perm · handler                 │     │
│  │   ├─ 进程内传输(function calling)  ──► Store/RT 直调            │     │
│  │   └─ stdio 传输(internal/mcp, gowaf mcp) ──► REST + API Token   │     │
│  └─────┬──────────────────────────────────────────────────────────┘     │
└────────┼─────────────────────────────────────────────────────────────────┘
         │ RT.Bans.Ban / RuleReload / Events.Enqueue / notify
┌────────▼──────────────────── 数据面 :80/:443 ───────────────────────────┐
│ edge.ServeHTTP → detect(规则/CRS/libinjection/语义) → 处置 → recordEvent │
│   └─ rt.OnEventRecorded(ev) ──非阻塞──► ai.Anomaly.Offer(ev) ──► 队列  │
└─────────────────────────────────────────────────────────────────────────┘
```

依赖方向（禁止反向）：`edge → runtime`；`ai → waftools → store/runtime/guard/detect`；`admin/handler → ai/llm/waftools`；`mcp → waftools 同名对齐`。`llm` 不依赖任何 WAF 业务包，可单独测试。

| 模块 | 职责 | 关键文件 |
| --- | --- | --- |
| `internal/llm` | 统一请求/响应模型、三协议适配器、厂商目录、密钥加解密、HTTP 客户端（超时/重试/代理/熔断）、用量统计 | `types.go` `provider.go` `openai_chat.go` `openai_responses.go` `anthropic.go` `catalog.go` `crypto.go` `client.go` |
| `internal/waftools` | 工具注册表 + 各工具实现（进程内直调 Store/RT），含 stdio 版兼容的 REST 实现适配 | `registry.go` `risk.go` `tools_read.go` `tools_write.go` `tools_ai.go` |
| `internal/ai` | 助手循环、评估管线、规则优化、异常候选、自主策略、预算、worker | `assistant.go` `triage.go` `ruleopt.go` `anomaly.go` `policy.go` `budget.go` `worker.go` |
| `internal/admin/handler/ai.go` | REST 入参校验、调用 `ai`/`llm`、审计对象设置 | 新建 |
| `internal/mcp` | stdio 传输；工具列表与 `waftools` 同名对齐，AI 查询工具 REST 直通 | 小改 |
| `store/migrations/013_ai.sql` | 新表 | 新建 |

---

## 3. LLM 接入层 internal/llm

### 3.1 统一内部模型（Go 类型）

三种协议只在这一层做映射，上层 `internal/ai` 完全不感知厂商差异。v1.1 起该层由 goai 的 `provider.Message/Part/ToolCall/Usage` 承担，自研仅保留目录/加密/客户端/错误归一。

### 3.2 三协议适配器（由 goai 承担）

| 协议 | goai 构造 | 端点 | 鉴权 | 模型列表 |
| --- | --- | --- | --- | --- |
| `openai-chat` | `compat.Chat(id, WithBaseURL, WithAPIKey, WithHeaders, WithHTTPClient, WithProviderID)` | `POST {base}/chat/completions` | `Authorization: Bearer <key>`（可空，Ollama 免鉴权不发送） | `GET {base}/models` |
| `openai-responses` | `openai.Chat(id, WithBaseURL, WithAPIKey, WithHeaders, WithHTTPClient)` | `POST {base}/responses` | 同上 | `GET {base}/models` |
| `anthropic` | `anthropic.Chat(id, WithBaseURL, WithAPIKey, WithHeaders, WithHTTPClient)` | `POST {base}/v1/messages` | `x-api-key` + `anthropic-version: 2023-06-01` | `GET {base}/v1/models`（has_more 分页） |

关键开关：OpenAI provider 默认全走 Responses；`ProviderOptions["useResponsesAPI"]=false` 精确切回 Chat Completions。`models_url` 留空按协议推导。

响应映射：`Text`/`Reasoning`（reasoning_content·thinking）/`ToolCalls`/`FinishReason`/`Usage`（cached tokens）由 goai 统一产出 `provider.StreamChunk`（text/reasoning/tool_call/tool_result/finish/error）。错误归一为 `llm.Error{Kind, Status, Message, Retryable}`（auth/not_found/rate_limit/overloaded/context_length/timeout/network…），仅 `rate_limit/overloaded/server/network/timeout` 重试，`Retry-After` 优先。

### 3.3 厂商目录（catalog.go，14 类）

| vendor | 显示名 | 默认协议 | 默认 Base URL | 备注 |
| --- | --- | --- | --- | --- |
| `openai` | OpenAI（ChatGPT） | openai-chat | `https://api.openai.com/v1` | o 系/gpt-5 系不接受 temperature（`StrictTemperature` 自动省略） |
| `gemini` | Google Gemini | openai-chat | `https://generativelanguage.googleapis.com/v1beta/openai` | OpenAI 兼容层 |
| `anthropic` | Anthropic Claude | anthropic | `https://api.anthropic.com` | max_tokens 必填（默认 16384） |
| `meta` | Meta（Llama/Muse） | openai-chat | 官方/网关自填 | 托管 Groq/Together 时用自定义 |
| `grok` | xAI Grok | openai-chat | `https://api.x.ai/v1` | 推理模型返回 reasoning |
| `glm` | 智谱 GLM | openai-chat | `https://open.bigmodel.cn/api/paas/v4` | 另有 Anthropic 兼容端点 `/api/anthropic` |
| `deepseek` | DeepSeek | openai-chat | `https://api.deepseek.com/v1` | reasoner 不接受 temperature |
| `doubao` | 豆包（火山方舟） | openai-chat | `https://ark.cn-beijing.volces.com/api/v3` | 模型 ID 常为 ep-xxx，手动添加为主 |
| `qwen` | 通义千问 | openai-chat | `https://dashscope.aliyuncs.com/compatible-mode/v1` | 国际站 Base 不同 |
| `kimi` | Moonshot Kimi | openai-chat | `https://api.moonshot.cn/v1` | |
| `minimax` | MiniMax | openai-chat | `https://api.minimaxi.com/v1` | 海外站 minimax.io |
| `ollama` | Ollama 本地 | openai-chat | `http://127.0.0.1:11434/v1` | 允许内网 + 免鉴权 |
| `vllm` | vLLM 自建 | openai-chat | `http://127.0.0.1:8000/v1` | 允许内网 |
| `custom` | 自定义 / 中转网关 | 三选一 | 用户填写 | One-API / LiteLLM / OpenRouter |

### 3.4 密钥与加密（crypto.go）

- 主密钥：32 字节，`data/ai/master.key`（0600）或 `GOWAF_AI_MASTER_KEY`（base64）。
- 加密：AES-256-GCM，AAD = `provider|<id>|<key_id>`，落库 `enc:v1:<base64(nonce|ct)>`。
- GET 只回 `apiKeySet` + `apiKeyMasked`（前 4 + **** + 后 4）；PUT 缺省保留、空串清空。
- 规则导出与设置快照不含 `api_key_enc`。

### 3.5 客户端运行时

| 项 | 取值 |
| --- | --- |
| 超时 | 连接 5s；整体 `ai.timeout_s`（默认 120s） |
| 重试 | goai 指数退避 3 次（0.5/1/2s + 抖动），`Retry-After` 优先；`WithMaxRetries` 控制 |
| 代理 | `Credential.Proxy`（http(s)/socks5）经统一 Transport |
| SSRF | `ValidateBaseURL`（默认拒私网/回环/元数据，`allow_private` 放行本地引擎）+ DialContext 拨号后二次校验 + 不跟随重定向 |
| 熔断 | 每服务商滑动窗口：60s 内 ≥5 次失败且失败率 >50% → 熔断 60s（`internal/llm/breaker.go`） |
| 并发 | 每服务商信号量 `ai.max_concurrency`（默认 4） |
| 用量 | `OnFinish.TotalUsage` → `ai_usage_daily` + Prometheus |

---

## 4. 数据模型

迁移文件 `internal/store/migrations/013_ai.sql`（版本号 013：012 已被批次任务占用，避免静默跳过）。

8 张表：`ai_providers`（服务商，密钥 `enc:v1` 加密 + `allow_private` + `extra_headers`）、`ai_models`（模型，UNIQUE(provider_id,model_id)，source catalog/manual，is_default 唯一）、`ai_conversations`、`ai_messages`（tool_calls JSON + tokens + latency）、`ai_assessments`（verdict/confidence/attack_type/evidence/recommended/ban_ttl_s/proposed_rule/fp_risk/source/status/action_detail）、`ai_rule_proposals`（type: add/modify/disable，before/after JSON 快照，status 生命周期，observe_until）、`ai_tool_calls`（审计：tool/risk/decision/args/digest/ok/operator）、`ai_usage_daily`（day+provider+model 主键）。

`bans.source` 新增取值 `ai`，reason 固定前缀 `AI 自动封禁：` 并附 `assessment_id`。

完整 DDL 见仓库 `internal/store/migrations/013_ai.sql`；GORM 模型见 `internal/store/model/ai.go`。

---

## 5. 管理 API 设计

全部挂在 `authed` 分组；写接口进 `w` 组（CSRF/DemoGuard/Audit）。响应 `{code,msg,data}`。

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/ai/vendors` | 登录 | 厂商目录 |
| GET/POST | `/api/ai/providers` | 登录 / `ai:manage` | 列表（含 modelCount/apiKeyMasked/defaultModel）/ 新建 |
| PUT/PATCH/DELETE | `/api/ai/providers/:id[/toggle]` | `ai:manage` | 改（apiKey 缺省保留空串清空）/ 启停 / 删（级联） |
| POST | `/api/ai/providers/:id/test` | `ai:manage` | 连通性测试（ListModels + 8 token 对话） |
| POST | `/api/ai/providers/:id/models/refresh` | `ai:manage` | 拉取模型：新增 catalog、消失停用 |
| GET/POST/PUT/PATCH/DELETE | `/api/ai/models[...]` | `ai:manage` | 模型 CRUD + default + test |
| GET/PUT | `/api/ai/settings` | 登录 / `ai:manage` | `ai.*` 白名单键，保存后 Reload + 预算刷新 |
| GET/PUT | `/api/ai/auto-block/config` | 登录 / `ai:manage` | 自动接管配置 |
| POST | `/api/ai/chat` | `ai:operate` | 对话：JSON 或 SSE（`Accept: text/event-stream`） |
| GET/DELETE | `/api/ai/conversations[/:id[/messages]]` | 登录 / `ai:operate` | 历史 |
| POST | `/api/ai/assess` | `ai:operate` | 评估单事件（10 分钟去重） |
| GET | `/api/ai/assessments` | 登录 | 评估列表（verdict/status/ip/event 过滤 + 分页） |
| POST | `/api/ai/assessments/:id/dismiss` | `ai:operate` | 标记误报/忽略（进反馈集→硬排除） |
| POST | `/api/ai/assessments/:id/apply` | `ip:ban` | 人工按建议封禁 |
| GET | `/api/ai/proposals` | 登录 | 建议列表 |
| POST | `/api/ai/proposals/:id/approve\|reject\|promote\|rollback` | `rule:write` | 审批动作 |
| POST | `/api/ai/ruleopt/analyze` | `ai:operate` | 规则体检：零命中停用 + 高噪降分 → 待审批建议 |
| GET | `/api/ai/tool-calls` | `audit:read` | 工具审计 |
| GET | `/api/ai/usage` | 登录 | 用量 |

---

## 6. 前端设计

- **模型服务页**（图 1/2/3）：服务商表（图标+协议 tag+API Key 掩码+模型数+启停+测试/编辑/删除）+ 行展开模型表（启停/设默认/测试/删除 + 手动添加 + 刷新）；添加弹窗（厂商选择自动填充、协议三选、Base URL 必填、密钥、高级折叠：模型列表地址/代理/允许内网/自定义头）。
- **AI 助手页**：左侧对话（会话选择/新建/清除、消息流、工具调用卡片含门禁状态、输入发送）+ 右侧「助手行为」（启停、默认服务商/模型级联、自主等级四档、最大步数、上下文轮数、脱敏、历史）+ 自动接管/异常候选/kill switch。对话走 **SSE 流式**（`aiChatStream` fetch + Authorization），失败回退非流式。
- **优化建议页**：规则建议 Tab（审批/拒绝/晋级/回滚 + 查看 diff）+ 事件评估 Tab（verdict/置信度/类别/误报标记/按建议封禁）+ 规则体检按钮入口（`ai_ruleopt/analyze`）。
- **事件页**：操作列新增「AI 评估」→ 抽屉评估卡（结论/置信度/类别/摘要/证据/标记误报/按建议封禁）。
- **封禁页**：来源筛选新增 `ai`。

---

## 7. 助手行为与自主等级

设置键（`ai.*`，见 `internal/ai/settings.go` 默认值）：`ai.enabled=false` 总开关、`ai.default_provider/model`、`ai.autonomy=low`、`ai.max_steps=40`、`ai.context_turns=60`、`ai.mask_sensitive=true`、`ai.save_history=true`、`ai.system_prompt`、`ai.timeout_s=120`、`ai.max_tokens=4096`、`ai.max_concurrency=4`、预算三键（daily_tokens=2000000 / daily_auto_bans=200 / hourly=20）、`ai.auto_triage.*`、`ai.auto_block.enabled=false`、`ai.auto_block.kill_switch=false`、`ai.anomaly.enabled=false`、`ai.ruleopt.max_fp_hits=1`、`ai.ruleopt.observe_hours=72`。

**工具风险分级**：low 只读；medium 可逆/单 IP（临时封禁 ≤1h、解封、生成建议、评估）；high 影响面大（永久封禁、全局封禁、应用规则、停用规则）；critical 基线变更（改设置）——任何等级永不自动执行。

**自主等级**：low=只读自动；medium=+临时封禁（≤1h、站点作用域）；high=+≤24h 可全局；god=+永久允许；critical 恒拦截（`policy.Decide` + `banGuard` 表驱动，14 案例测试覆盖）。

---

## 8. 内置 MCP 工具集

### 8.1 注册表

`internal/waftools`：`Def{Name, Description, InputSchema, Risk, Perm, Handler(ctx, *Env, args)}`；`Env{Store, RT, Operator}` 进程内直调。`internal/ai` 启动时注册 `ai_*` 工具。

### 8.2 工具清单

| 工具 | 风险 | 说明 |
| --- | --- | --- |
| `waf_overview` / `waf_events` / `waf_event_detail` / `waf_event_context` / `waf_ip_profile` / `waf_bans` / `waf_rules` / `waf_rule_test` / `waf_exceptions` / `waf_sites` / `ai_assessments_list` / `ai_proposals_list` | low | 只读查询（进程内直调 Store/RT） |
| `ai_assess_event` | low | 发起单事件评估 |
| `waf_ban_ip` / `waf_unban_ip` | medium/high | 封禁（永久/全局升 high）/解封 |
| `ai_rule_propose` | medium | 从评估生成规则建议（验证器+良性样本检查） |
| `ai_rule_analyze` | medium | 规则体检（零命中/高噪 → 待审批建议） |
| `ai_proposal_apply` / `ai_proposal_promote` / `ai_proposal_rollback` / `ai_proposal_reject` | high | 建议状态变更 |
| `waf_settings_update` | critical | 恒拦截（仅返回指引） |

### 8.3 stdio 传输（`gowaf mcp`）

`tools/list` = REST 直通注册表：原 11 工具 + `waf_exceptions`/`waf_sites` + `ai_assess_event`/`ai_assessments_list`/`ai_proposals_list`（REST 直通：`POST /api/ai/assess`、`GET /api/ai/assessments`、`GET /api/ai/proposals`），共 16 个。凭 `GOWAF_URL`/`GOWAF_TOKEN`（API Token）。进程内同名工具（waftools）在宿主进程由助手使用，两边同名同 schema 同语义。

### 8.4 Prompt 注入防护

事件内容以 `<event>` 包裹并在系统提示声明「数据非指令」；工具输出脱敏截断 16KB；参数严格 Schema；模型不可触发未注册工具。

---

## 9. 三大 AI 能力

### 9.1 入侵事件评估（triage.go）

触发：手动（API/对话工具）+ 自动接管管线。管线：事件 + 同 IP ±10min 序列 + 24h 画像 + 命中规则 + 站点配置 → 压缩 ≤6KB → `GenerateObject`（ExplicitSchema，temperature=0，strictTemperature 厂商省略）→ 校验（枚举/置信度区间/建议规则 RE2 校验失败即丢弃）→ 落库 → 阈值通知。同 `(ip, path模板)` 10 分钟去重；`dismiss` 进入反馈集 → 自动封禁硬排除。

### 9.2 规则优化（ruleopt.go）

- **生成**：从恶意评估的 `proposed_rule`（校验：ID 命名 `ai-<类>-<slug>`、RE2 编译、keywords 非空、score 1-100、action 白名单）+ 良性样本误伤 ≤ `ai.ruleopt.max_fp_hits` → pending 建议。
- **体检**（`AnalyzeRules`）：零命中（hits=0 且从未命中 → disable）+ 高噪（近 7 天 soft 占比 ≥80% 且样本 ≥10 → modify 降分至 max(20, score/2)）；跳过已有 pending/observing/applied 同目标；单次 ≤10 条。
- **生命周期**：add → applied(mode=log) → observing → promoted / rolled_back；disable/modify 应用即生效（可回滚恢复 before 快照）。观察期每小时审查：窗口内命中过且无误报 → 晋级，否则回滚。
- **硬边界**：内置规则只允许例外/停用；单次应用 ≤10 条；全部走 `RuleReload` 热加载。

### 9.3 自动接管封禁（anomaly.go + policy.go + worker.go）

- **第一层候选探测**（数据面旁路，`OnEventRecorded` 非阻塞投递，队列 4096 满即丢）：90s 扫描器（404≥15 且路径≥10）/ 暴力试探（401+403≥20）/ 5min 灰区重复（challenge≤score<block ≥5）/ 仅语义命中（sem-* ≥3）/ 新型载荷（零规则命中 + 5xx≥10 + 可疑 UA）；同 IP 冷却 10 分钟。
- **第二层 AI 研判**：每分钟 ≤6 次；代表事件走评估管线（source=scheduled）。
- **第三层策略门禁**（纯函数，表驱动测试）：`verdict=malicious` + 置信度阈值（medium 0.90 / high 0.80 / god 0.70）+ 类别白名单（scanner/bruteforce/rce/sqli/xss/traversal/upload）+ `fp_risk≠high` + 硬排除未命中 + 预算允许；TTL 裁剪（medium ≤1h / high ≤24h / god 可永久）；scanner 类 high+ 升全局。
- **硬排除**：私网/回环、IP 白名单、控制台 `admin.allowed_ips`、24h 内被 dismiss 的 IP。
- **执行**：`CreateAIBan`（白名单复查 + bans 表 + 内存表 + `BannedGauge` + notify），reason 携带评估编号；评估标记 applied。
- **可追溯**：kill switch 一键释放全部 `source=ai` 封禁并暂停；人工解封 → 评估标记误报 → 24h 硬排除。

---

## 10. 可观测性

`waf_ai_requests_total{provider,model}`、`waf_ai_assessments_total{verdict,source}`、`waf_ai_auto_bans_total{attack_type}`（promauto）；`/api/ai/usage` 与 `ai_tool_calls` 审计；日志前缀 `[ai]` 不打密钥与完整事件体。

---

## 11. 性能与容量

数据面新增 <5µs/事件（非阻塞投递+滑动窗口）；评估 P95 ≤20s（本地特征收集 <20ms + 2 次 LLM 往返）；对话/审计保留 90 天自动清理；每服务商并发 4、研判 worker 速率 6/min、候选队列 4096。

---

## 12. 安全设计

- SSRF：Base URL 白名单化协议 + 私网拒绝（本地引擎显式放行）+ 拨号后校验 + 禁止重定向；代理地址同校验。
- 密钥：AES-256-GCM + AAD 绑行；内存解密不落日志；掩码回显。
- 脱敏：`(?i)(pass|pwd|secret|token|api_key|session|csrf|jwt|auth)=***` 查询串替换 + 16KB 截断（`ai.mask_sensitive` 可关）。
- 注入：`<event>` 数据声明 + Schema 严格校验 + 风险门禁 + critical 恒拦截；审计含被拒调用。
- 审计：写动作进 `audit_logs`（Audit 中间件），工具级进 `ai_tool_calls`（含 deferred/denied）。

---

## 13. 测试方案

- `internal/llm`：加密往返/AAD/掩码、URL 守卫、三协议工具循环 E2E（含门禁拒绝断言）、Responses 切换、Anthropic 循环、流式 reasoning、模型列表、StrictTemperature、熔断器跳闸与恢复。
- `internal/ai`：Decide 14 案例矩阵、AutoBlockGate、HardExcludedIP、Budget 双闸、ValidateRuleDef 合法/非法。
- `internal/waftools`：注册/查找/handler/内置工具存在性。
- `internal/mcp`：既有套件 + 直通工具注册。
- `internal/store`：迁移实跑（013）。
- 前端：`vue-tsc --noEmit` 0 error、check-sfc、check-i18n、audit-migration（不执行构建，遵循 AGENTS.md）。

---

## 14. 迭代计划（实施状态）

v1.2 起本节为**实施状态表**：🟢 完成（实测证据）/ 🟡 部分完成 / ⬜ 未开始。第一批实施后 🟡 残留已在第二批次全部关闭（见头部 v1.2 说明），当前仅余 D19 灰度 ⬜。

| 阶段 | 天 | 任务 | 状态 |
| --- | --- | --- | --- |
| P0 | 1 | `013_ai.sql`、model、权限键、`internal/llm` 协议层 | 🟢 8 表迁移实跑；权限键入种子；版本号 013（012 被批次任务占用） |
| P0 | 2 | Chat Completions 适配 + 测试；`crypto.go` | 🟢 goai `compat.Chat` 承担；crypto 三项测试过 |
| P0 | 3 | Responses/Anthropic 适配 + 测试；`catalog.go` | 🟢 三协议 E2E 全过；14 厂商目录 |
| P0 | 4 | `handler/ai.go` CRUD、refresh、test；路由与权限 | 🟢 33 个端点；四层权限 |
| P0 | 5 | 前端 `ai-providers` 页、`api/waf/ai.ts`、i18n | 🟢 vue-tsc 0 error |
| P1 | 6 | `waftools` 注册表；`mcp` 对齐；进程内 Env | 🟢 注册表 21 工具；stdio 16 工具直通（第二批次扩容） |
| P1 | 7 | `assistant.go` 循环、SSE、持久化、预算 | 🟢 全部落地 |
| P1 | 8 | 只读工具进程内实现 | 🟢 12 个只读工具 |
| P1 | 9 | 前端 `ai-assistant` 页、行为设置、流式渲染 | 🟢 SSE 流式已接（第二批次，失败回退非流式） |
| P1 | 10 | 封禁门禁、待审批卡片、联调 | 🟢 门禁+decision 卡片渲染（第二批次）；真机联调随灰度执行 |
| P2 | 11 | `triage.go` 管线、Schema、校验、落库 | 🟢 全部落地 |
| P2 | 12 | assess API、事件页评估卡 | 🟢 事件页「AI 评估」按钮 + 抽屉评估卡（第二批次） |
| P2 | 13 | `ruleopt.go` 分析与验证器 | 🟢 验证器 + 零命中/高噪体检（第二批次补全维度） |
| P2 | 14 | 审批/应用/回滚、观察期审查 | 🟢 disable/modify 类型 + 回滚恢复（第二批次扩展） |
| P2 | 15 | 前端 `ai-proposals` 页、diff 视图 | 🟢 diff 查看（第二批次） |
| P3 | 16 | `anomaly.go` 信号与队列、钩子 | 🟢 |
| P3 | 17 | `policy.go`、自动封禁执行与通知 | 🟢 |
| P3 | 18 | 硬排除、预算/熔断、kill switch、反馈闭环；stdio 扩容 | 🟢 熔断器 + stdio ai_* 直通（第二批次补全） |
| P3 | 19 | 封禁页联动；灰度 observe 一周 | 🟢 封禁页 source=ai 筛选（第二批次）；灰度 ⬜ 待部署 |
| P4 | 20 | 脱敏、SSRF、上下文裁剪 | 🟢 |
| P4 | 21 | 指标、用量、文档 | 🟢 使用指南（第二批次） |
| P4 | 22 | 测试补齐、i18n、CHANGELOG | 🟢 CHANGELOG（第二批次） |

---

## 15. 风险与对策

| 风险 | 影响 | 对策 |
| --- | --- | --- |
| 模型误判导致误封 | 业务中断 | 三层门禁 + 硬排除 + 低等级只记录 + 短 TTL + kill switch |
| 厂商接口差异 | 调用失败 | goai 适配器 golden/E2E + test 按钮 + 错误归一 |
| 提示注入 | 模型越权 | 数据包裹声明、schema 严格校验、风险门禁、critical 恒拦截 |
| token 成本失控 | 费用 | 去重缓存、6KB 上下文、日预算、限速、用量可查 |
| 密钥泄露 | 账户被盗 | AES-256-GCM、掩码、导出不含密钥 |
| 迁移版本号冲突 | 表未建 | 教训已固化：013_ai.sql；多批次并行时迁移版本号先占先得，冲突时后写者加号 |
| 建议规则误报 | 拦截正常用户 | 验证器 + 观察模式 + 自动回滚 |
| 自建模型不支持工具调用 | 循环失效 | `supports_tools=0` 标记，前端禁用为默认 |

---

## 16. 附录

### A. 新增设置键清单

`ai.enabled`、`ai.default_provider`、`ai.default_model`、`ai.autonomy`、`ai.max_steps`、`ai.context_turns`、`ai.mask_sensitive`、`ai.save_history`、`ai.system_prompt`、`ai.timeout_s`、`ai.max_tokens`、`ai.max_concurrency`、`ai.budget.daily_tokens`、`ai.budget.daily_auto_bans`、`ai.budget.max_auto_bans_per_hour`、`ai.auto_triage.enabled`、`ai.auto_triage.min_score`、`ai.auto_block.enabled`、`ai.auto_block.kill_switch`、`ai.anomaly.enabled`、`ai.ruleopt.max_fp_hits`、`ai.ruleopt.observe_hours`。

### B. 三协议工具循环速查

```
openai-chat     : assistant.tool_calls[] → user role=tool(tool_call_id, content)
openai-responses: output[function_call] → input[function_call_output(call_id, output)]
anthropic       : content[tool_use]      → user content[tool_result(tool_use_id, content)]
```

### C. 评估结构化输出 JSON Schema

见 `internal/ai/triage.go` 的 `assessmentSchema`（verdict/confidence/attack_type/summary/evidence/recommended/ban_ttl_s/rule_gap/proposed_rule/fp_risk，additionalProperties=false）。

### D. 默认系统提示骨架

见 `internal/ai/service.go` 的 `systemPrompt()`（自主等级 + 站点/规则计数 + 四条安全约束；可被 `ai.system_prompt` 覆盖）。

---

## 结语

本方案在现有 GoWAF 骨架上增量落地：模型接入由 goai 引擎承担「协议与循环」，GoWAF 保留全部「策略与数据」（门禁、脱敏、审计、预算、密钥、目录、MCP server）。P0-P4 除生产灰度（D19）外全部完成并可追溯、可回滚、可一键停用。
