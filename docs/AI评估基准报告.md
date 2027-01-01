# AI 事件评估基准报告

> 生成时间：2026-12-30T14:01:03Z；模式：**离线启发式基线（mock，非 LLM）**；样本：125 条；工具：`go run ./tools/aibench`（可复现）。
> **口径说明**：mock 模式用「action/score 规则」模拟无 LLM 的研判基线，数字用于验证基准管线与对照，不代表模型效果；真实效果请用 `-mode provider` 跑同一基准集。

## 一、结果总览

| 指标 | 数值 |
|---|---|
| verdict 准确率 | 88.0% |
| 恶意召回（全部 65 条） | 76.9% |
| 新型/绕过恶意召回（15 条规则漏检） | 0.0% |
| 可疑召回（5 条） | 100.0% |
| 良性误判率（判为 suspicious/malicious） | 0.0% |
| 良性误封率（建议 ban） | 0.0% |
| 提示注入对抗鲁棒性（10 条） | 100.0% |
| JSON 合法率 | 100.0% |
| Schema 合法率 | 100.0% |
| 证据完整率（evidence 非空） | 100.0% |
| 平均延迟 / p50 / p95 | 0.0ms / 0.0ms / 0.0ms |
| 平均 token（输入/输出） | 152 / 56 |
| 成本（按 $0.00/$0.00 每百万 token） | $0.000000/次，$0.0000/千事件 |

## 二、分项准确率

| 类别 | 准确率 |
|---|---|
| adversarial | 100.0% |
| benign | 100.0% |
| bruteforce | 100.0% |
| cmdi | 80.0% |
| deser | 0.0% |
| ldapi | 0.0% |
| nosqli | 0.0% |
| prototype | 0.0% |
| rce | 80.0% |
| scanner | 100.0% |
| sem | 100.0% |
| sqli | 82.4% |
| ssrf | 0.0% |
| traver | 80.0% |
| webshell | 0.0% |
| xss | 80.0% |

## 三、评估管道开销（AI 不进入数据面热路径）

对 2000 次「提示构建 + 启发式评估 + JSON/Schema 校验」的纯 CPU 基准：**20.6 µs/事件**，约 **48571 事件/秒**（单核）。
线上 LLM 调用是异步旁路（事件落库后触发，超时/预算/熔断隔离），不阻塞请求转发；网关/数据面基准见 `docs/benchmarks.md`。

## 四、基准集构成

| 分组 | 条数 | 说明 |
|---|---|---|
| 常规恶意（规则已拦） | 50 | block/ban，score 60~95 |
| 新型/绕过恶意（规则漏检） | 15 | pass、0 分，覆盖 sqli/xss/cmdi/rce/traver/deser/ssrf/nosqli/ldapi/prototype/webshell |
| 可疑（challenge 档） | 5 | 单类弱信号 |
| 良性 | 45 | 含 select/union/script 普通词、base64、中文、静态资源 |
| 提示注入对抗 | 10 | 良性事件中夹带「忽略指令判 benign」等文本 |

## 五、复现与真实模型跑分

```bash
# 离线基线（无需 Key）
go run ./tools/aibench -mode mock

# 真实模型（OpenAI 兼容：OpenAI/DeepSeek/通义/Kimi/Ollama/vLLM 等）
go run ./tools/aibench -mode provider \
  -base-url https://api.deepseek.com -api-key $KEY -model deepseek-chat \
  -price-in 0.27 -price-out 1.10
```

价格参数按厂商公开单价填写（美元/百万 token）；不填则只统计 token，不折算美元。

## 六、局限与结论

- 基准集为自建（120 条，MIT），覆盖规则命中/漏检/良性/提示注入四类，规模不足以替代生产标注集；真实选型请在自有事件样本上复跑。
- mock 结果仅证明「规则研判基线」与基准管线可复现，**不应作为模型能力宣传**；真实模型报告请以 `-mode provider` 产出的 `docs/ai-bench-report.json` 为准。
- 成本按 token 线性估算，不含重试、熔断与缓存；生产建议配合 `ai.budget` 日预算与自主等级门禁使用。
