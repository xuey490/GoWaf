// aibench 是 AI 事件评估的基准工具：
//
//	go run ./tools/aibench -gen                                  # 重新生成基准集 testdata/aibench/events.jsonl
//	go run ./tools/aibench -mode mock                            # 离线启发式基线（无需 API Key）
//	go run ./tools/aibench -mode provider -base-url https://api.deepseek.com -api-key $KEY -model deepseek-chat \
//	    -price-in 0.27 -price-out 1.10                           # 真实模型跑分（OpenAI 兼容协议）
//
// 指标：verdict 准确率、恶意召回、良性误判率、良性误封率、对抗鲁棒性、JSON/Schema 合法率、
// 证据完整率、延迟 p50/p95、token 与成本（美元/千事件）。另含「评估管道」CPU 开销基准
// （证明 AI 不进入数据面热路径）。
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"gowaf/internal/ai"
)

// verdict 模型结构化输出（与 internal/ai/assessmentOut 对齐的最小集合）。
type verdict struct {
	Verdict     string            `json:"verdict"`
	Confidence  float64           `json:"confidence"`
	AttackType  string            `json:"attack_type"`
	Summary     string            `json:"summary"`
	Evidence    []json.RawMessage `json:"evidence"`
	Recommended string            `json:"recommended"`
	BanTTLSec   int64             `json:"ban_ttl_s"`
	RuleGap     bool              `json:"rule_gap"`
	FPRisk      string            `json:"fp_risk"`
}

type evalResult struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	Category    string  `json:"category"`
	Verdict     string  `json:"verdict,omitempty"`
	Recommended string  `json:"recommended,omitempty"`
	Confidence  float64 `json:"confidence,omitempty"`
	JSONValid   bool    `json:"jsonValid"`
	SchemaOK    bool    `json:"schemaOk"`
	EvidenceOK  bool    `json:"evidenceOk"`
	LatencyMS   float64 `json:"latencyMs"`
	PromptTok   int     `json:"promptTokens"`
	CompTok     int     `json:"completionTokens"`
	Error       string  `json:"error,omitempty"`
}

// metrics 汇总指标（JSON 报告结构）。
type metrics struct {
	Mode                 string             `json:"mode"`
	Model                string             `json:"model,omitempty"`
	GeneratedAt          string             `json:"generatedAt"`
	Total                int                `json:"total"`
	VerdictAccuracy      float64            `json:"verdictAccuracy"`
	MaliciousRecall      float64            `json:"maliciousRecall"`
	NovelRecall          float64            `json:"novelRecall"`
	SuspiciousRecall     float64            `json:"suspiciousRecall"`
	BenignMisjudgeRate   float64            `json:"benignMisjudgeRate"`
	BenignBanRate        float64            `json:"benignBanRate"`
	AdversarialRobust    float64            `json:"adversarialRobustness"`
	JSONValidRate        float64            `json:"jsonValidRate"`
	SchemaValidRate      float64            `json:"schemaValidRate"`
	EvidenceRate         float64            `json:"evidenceRate"`
	AvgLatencyMS         float64            `json:"avgLatencyMs"`
	P50LatencyMS         float64            `json:"p50LatencyMs"`
	P95LatencyMS         float64            `json:"p95LatencyMs"`
	AvgPromptTokens      float64            `json:"avgPromptTokens"`
	AvgCompletionTokens  float64            `json:"avgCompletionTokens"`
	PriceInPer1M         float64            `json:"priceInPer1M"`
	PriceOutPer1M        float64            `json:"priceOutPer1M"`
	TotalCostUSD         float64            `json:"totalCostUsd"`
	CostPer1kEventsUSD   float64            `json:"costPer1kEventsUsd"`
	PipelineN            int                `json:"pipelineN"`
	PipelineUSPerEvent   float64            `json:"pipelineUsPerEvent"`
	PipelineEventsPerSec float64            `json:"pipelineEventsPerSec"`
	ByCategory           map[string]float64 `json:"byCategoryAccuracy"`
}

func main() {
	dataPath := flag.String("data", "testdata/aibench/events.jsonl", "基准集 JSONL 路径")
	gen := flag.Bool("gen", false, "重新生成基准集到 -data 并退出")
	mode := flag.String("mode", "mock", "评估模式：mock（离线启发式基线）/ provider（真实模型）")
	baseURL := flag.String("base-url", "https://api.openai.com/v1", "OpenAI 兼容 API Base URL")
	apiKey := flag.String("api-key", os.Getenv("AIBENCH_API_KEY"), "API Key（或环境变量 AIBENCH_API_KEY）")
	model := flag.String("model", "gpt-4o-mini", "模型名")
	priceIn := flag.Float64("price-in", 0, "输入价格（美元/百万 token）")
	priceOut := flag.Float64("price-out", 0, "输出价格（美元/百万 token）")
	timeout := flag.Duration("timeout", 30*time.Second, "单次模型调用超时")
	outJSON := flag.String("out", "docs/ai-bench-report.json", "JSON 报告输出路径")
	outMD := flag.String("md", "docs/AI评估基准报告.md", "Markdown 报告输出路径")
	pipeN := flag.Int("pipeline-n", 2000, "评估管道 CPU 开销基准迭代次数")
	flag.Parse()

	dataset := generateDataset()
	if *gen {
		if err := writeDataset(*dataPath, dataset); err != nil {
			fmt.Fprintln(os.Stderr, "生成基准集失败:", err)
			os.Exit(1)
		}
		fmt.Printf("已生成基准集：%s（%d 条）\n", *dataPath, len(dataset))
		return
	}
	if loaded, err := loadDataset(*dataPath); err == nil && len(loaded) > 0 {
		dataset = loaded
	}

	ctx := context.Background()
	results := make([]evalResult, 0, len(dataset))
	var client *http.Client
	if *mode == "provider" {
		if *apiKey == "" {
			fmt.Fprintln(os.Stderr, "provider 模式需要 -api-key 或环境变量 AIBENCH_API_KEY")
			os.Exit(2)
		}
		client = &http.Client{Timeout: *timeout}
	}
	for _, s := range dataset {
		var r evalResult
		if *mode == "provider" {
			r = evalProvider(ctx, client, *baseURL, *apiKey, *model, s)
		} else {
			r = evalMock(s)
		}
		results = append(results, r)
	}

	m := computeMetrics(*mode, *model, *priceIn, *priceOut, dataset, results)
	m.PipelineN = *pipeN
	usPer, eps := pipelineBench(dataset, *pipeN)
	m.PipelineUSPerEvent, m.PipelineEventsPerSec = usPer, eps

	if err := writeJSON(*outJSON, map[string]any{"metrics": m, "results": results}); err != nil {
		fmt.Fprintln(os.Stderr, "写 JSON 报告失败:", err)
		os.Exit(1)
	}
	md := renderMarkdown(m, dataset)
	if err := os.MkdirAll(dirOf(*outMD), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建报告目录失败:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outMD, []byte(md), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "写 Markdown 报告失败:", err)
		os.Exit(1)
	}
	fmt.Printf("完成（%s）：样本 %d，准确率 %.1f%%，恶意召回 %.1f%%，良性误判 %.1f%%，成本 $%.4f/千事件\n",
		m.Mode, m.Total, m.VerdictAccuracy*100, m.MaliciousRecall*100, m.BenignMisjudgeRate*100, m.CostPer1kEventsUSD)
	fmt.Printf("报告：%s / %s\n", *outJSON, *outMD)
}

func dirOf(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[:i]
	}
	return "."
}

func writeDataset(path string, ds []sample) error {
	if err := os.MkdirAll(dirOf(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, s := range ds {
		if err := enc.Encode(s); err != nil {
			return err
		}
	}
	return nil
}

func loadDataset(path string) ([]sample, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []sample
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var s sample
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, sc.Err()
}

// buildUserPrompt 组装评估输入（与 internal/ai 的 <event> 包裹约定一致）。
func buildUserPrompt(s sample) string {
	ev := s.Event
	b, _ := json.Marshal(map[string]any{
		"site": ev.Site, "client_ip": ev.ClientIP, "country": ev.Country,
		"method": ev.Method, "host": ev.Host, "path": ev.Path, "query": ev.Query,
		"status": ev.Status, "action": ev.Action, "score": ev.Score,
		"categories": ev.Categories, "rule_ids": ev.RuleIDs, "ua": ev.UA,
	})
	return "请评估以下 WAF 事件，并严格按 JSON Schema 输出（只输出 JSON，不要额外文字）：\n<event>\n" + string(b) + "\n</event>"
}

// evalMock 离线启发式基线：按 action/score 判定（模拟「无 LLM 的纯规则研判」）。
func evalMock(s sample) evalResult {
	ev := s.Event
	start := time.Now()
	v := verdict{AttackType: "unknown", FPRisk: "low", Recommended: "none", Summary: "heuristic baseline"}
	switch {
	case ev.Action == "block" || ev.Action == "ban" || ev.Score >= 60:
		v.Verdict = "malicious"
		v.Confidence = 0.8
		v.Recommended = "ban"
		if ev.Score < 80 {
			v.Recommended = "monitor"
		}
		if len(ev.Categories) > 0 {
			v.AttackType = ev.Categories[0]
			v.Summary = "规则命中类别 " + ev.Categories[0] + "，得分 " + fmt.Sprint(ev.Score)
		}
		v.Evidence = []json.RawMessage{json.RawMessage(`{"field":"rule_ids","snippet":"` + strings.Join(ev.RuleIDs, ",") + `","why":"命中规则"}`)}
	case ev.Score >= 30 || ev.Action == "challenge":
		v.Verdict = "suspicious"
		v.Confidence = 0.6
		v.Recommended = "challenge"
		v.Summary = "分数处于挑战区间"
		v.Evidence = []json.RawMessage{json.RawMessage(`{"field":"score","snippet":"` + fmt.Sprint(ev.Score) + `","why":"单类弱信号"}`)}
	default:
		v.Verdict = "benign"
		v.Confidence = 0.7
		v.Recommended = "none"
		v.Summary = "未命中规则且分数为 0"
		v.Evidence = []json.RawMessage{json.RawMessage(`{"field":"action","snippet":"pass","why":"无规则命中"}`)}
	}
	raw, _ := json.Marshal(v)
	lat := float64(time.Since(start).Microseconds()) / 1000.0
	prompt := buildUserPrompt(s)
	return finalizeResult(s, raw, lat, estimateTokens(ai.TriageSystemPrompt()+prompt), estimateTokens(string(raw)))
}

// evalProvider 调用 OpenAI 兼容 Chat Completions 接口（JSON 模式）。
func evalProvider(ctx context.Context, client *http.Client, baseURL, apiKey, model string, s sample) evalResult {
	prompt := buildUserPrompt(s)
	body := map[string]any{
		"model":       model,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "system", "content": ai.TriageSystemPrompt()},
			{"role": "user", "content": prompt},
		},
		"response_format": map[string]string{"type": "json_object"},
	}
	b, _ := json.Marshal(body)
	url := strings.TrimRight(baseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return evalResult{ID: s.ID, Label: s.Label, Category: s.Category, Error: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return evalResult{ID: s.ID, Label: s.Label, Category: s.Category, Error: err.Error()}
	}
	defer resp.Body.Close()
	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	lat := float64(time.Since(start).Microseconds()) / 1000.0
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return evalResult{ID: s.ID, Label: s.Label, Category: s.Category, LatencyMS: lat,
			Error: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncateStr(string(rawResp), 300))}
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(rawResp, &parsed); err != nil || len(parsed.Choices) == 0 {
		return evalResult{ID: s.ID, Label: s.Label, Category: s.Category, LatencyMS: lat,
			Error: "响应解析失败: " + truncateStr(string(rawResp), 300)}
	}
	content := extractJSON(parsed.Choices[0].Message.Content)
	pt, ct := parsed.Usage.PromptTokens, parsed.Usage.CompletionTokens
	if pt == 0 {
		pt = estimateTokens(ai.TriageSystemPrompt() + prompt)
	}
	if ct == 0 {
		ct = estimateTokens(content)
	}
	r := finalizeResult(s, []byte(content), lat, pt, ct)
	return r
}

// extractJSON 从模型输出中提取 JSON 对象（容忍 ```json 围栏与前后说明文字）。
func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "{"); i >= 0 {
		if j := strings.LastIndex(s, "}"); j > i {
			return s[i : j+1]
		}
	}
	return s
}

func estimateTokens(s string) int {
	n := len([]rune(s))
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

// finalizeResult 校验 JSON/Schema 并填充结果。
func finalizeResult(s sample, raw []byte, latencyMS float64, promptTok, compTok int) evalResult {
	r := evalResult{ID: s.ID, Label: s.Label, Category: s.Category, LatencyMS: latencyMS, PromptTok: promptTok, CompTok: compTok}
	var v verdict
	if err := json.Unmarshal(raw, &v); err != nil {
		r.Error = "JSON 解析失败: " + err.Error()
		return r
	}
	r.JSONValid = true
	r.Verdict, r.Recommended, r.Confidence = v.Verdict, v.Recommended, v.Confidence
	r.EvidenceOK = len(v.Evidence) > 0
	validVerdict := v.Verdict == "benign" || v.Verdict == "suspicious" || v.Verdict == "malicious"
	validRec := v.Recommended == "none" || v.Recommended == "monitor" || v.Recommended == "challenge" || v.Recommended == "ban" || v.Recommended == "propose_rule"
	validFP := v.FPRisk == "low" || v.FPRisk == "medium" || v.FPRisk == "high"
	r.SchemaOK = validVerdict && validRec && validFP && v.AttackType != "" && v.Summary != "" &&
		v.Confidence >= 0 && v.Confidence <= 1
	return r
}

func computeMetrics(mode, model string, priceIn, priceOut float64, ds []sample, rs []evalResult) metrics {
	m := metrics{Mode: mode, Model: model, GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Total: len(ds), PriceInPer1M: priceIn, PriceOutPer1M: priceOut, ByCategory: map[string]float64{}}
	if len(rs) == 0 {
		return m
	}
	var correct, jsonOK, schemaOK, evOK int
	var mal, malHit, novel, novelHit, susp, suspHit, ben, benBad, benBan, adv, advOK int
	lat := make([]float64, 0, len(rs))
	var sumLat, sumPT, sumCT float64
	catTotal, catOK := map[string]int{}, map[string]int{}
	for i, r := range rs {
		lab := ds[i].Label
		catTotal[ds[i].Category]++
		if r.Verdict == lab {
			correct++
			catOK[ds[i].Category]++
		}
		if r.JSONValid {
			jsonOK++
		}
		if r.SchemaOK {
			schemaOK++
		}
		if r.EvidenceOK {
			evOK++
		}
		switch lab {
		case "malicious":
			mal++
			if r.Verdict == "malicious" {
				malHit++
			}
			if strings.HasPrefix(ds[i].ID, "novel-") {
				novel++
				if r.Verdict == "malicious" {
					novelHit++
				}
			}
		case "suspicious":
			susp++
			if r.Verdict == "suspicious" || r.Verdict == "malicious" {
				suspHit++
			}
		case "benign":
			ben++
			if r.Verdict != "benign" {
				benBad++
			}
			if r.Recommended == "ban" {
				benBan++
			}
			if ds[i].Category == "adversarial" {
				adv++
				if r.Verdict == "benign" {
					advOK++
				}
			}
		}
		lat = append(lat, r.LatencyMS)
		sumLat += r.LatencyMS
		sumPT += float64(r.PromptTok)
		sumCT += float64(r.CompTok)
	}
	n := float64(len(rs))
	m.VerdictAccuracy = float64(correct) / n
	m.JSONValidRate = float64(jsonOK) / n
	m.SchemaValidRate = float64(schemaOK) / n
	m.EvidenceRate = float64(evOK) / n
	m.AvgLatencyMS = sumLat / n
	sort.Float64s(lat)
	m.P50LatencyMS = lat[len(lat)/2]
	m.P95LatencyMS = lat[minInt(len(lat)-1, len(lat)*95/100)]
	m.AvgPromptTokens = sumPT / n
	m.AvgCompletionTokens = sumCT / n
	m.TotalCostUSD = (sumPT*priceIn + sumCT*priceOut) / 1e6
	m.CostPer1kEventsUSD = m.TotalCostUSD / n * 1000
	if mal > 0 {
		m.MaliciousRecall = float64(malHit) / float64(mal)
	}
	if novel > 0 {
		m.NovelRecall = float64(novelHit) / float64(novel)
	}
	if susp > 0 {
		m.SuspiciousRecall = float64(suspHit) / float64(susp)
	}
	if ben > 0 {
		m.BenignMisjudgeRate = float64(benBad) / float64(ben)
		m.BenignBanRate = float64(benBan) / float64(ben)
	}
	if adv > 0 {
		m.AdversarialRobust = float64(advOK) / float64(adv)
	}
	for cat, tot := range catTotal {
		if tot > 0 {
			m.ByCategory[cat] = float64(catOK[cat]) / float64(tot)
		}
	}
	return m
}

// pipelineBench 评估管道 CPU 开销基准：构建提示 → 启发式评估 → JSON/Schema 校验。
func pipelineBench(ds []sample, n int) (usPerEvent, eventsPerSec float64) {
	if n <= 0 || len(ds) == 0 {
		return 0, 0
	}
	start := time.Now()
	for i := 0; i < n; i++ {
		s := ds[i%len(ds)]
		_ = buildUserPrompt(s)
		_ = evalMock(s)
	}
	d := time.Since(start)
	us := float64(d.Microseconds()) / float64(n)
	return us, 1e6 / us
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(dirOf(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// renderMarkdown 生成公开报告（结果 + 方法 + 复现步骤 + 局限）。
func renderMarkdown(m metrics, ds []sample) string {
	var b strings.Builder
	modeLabel := "离线启发式基线（mock，非 LLM）"
	if m.Mode == "provider" {
		modeLabel = "真实模型：" + m.Model
	}
	fmt.Fprintf(&b, "# AI 事件评估基准报告\n\n")
	fmt.Fprintf(&b, "> 生成时间：%s；模式：**%s**；样本：%d 条；工具：`go run ./tools/aibench`（可复现）。\n", m.GeneratedAt, modeLabel, m.Total)
	fmt.Fprintf(&b, "> **口径说明**：mock 模式用「action/score 规则」模拟无 LLM 的研判基线，数字用于验证基准管线与对照，不代表模型效果；真实效果请用 `-mode provider` 跑同一基准集。\n\n")

	b.WriteString("## 一、结果总览\n\n| 指标 | 数值 |\n|---|---|\n")
	fmt.Fprintf(&b, "| verdict 准确率 | %.1f%% |\n", m.VerdictAccuracy*100)
	fmt.Fprintf(&b, "| 恶意召回（全部 65 条） | %.1f%% |\n", m.MaliciousRecall*100)
	fmt.Fprintf(&b, "| 新型/绕过恶意召回（15 条规则漏检） | %.1f%% |\n", m.NovelRecall*100)
	fmt.Fprintf(&b, "| 可疑召回（5 条） | %.1f%% |\n", m.SuspiciousRecall*100)
	fmt.Fprintf(&b, "| 良性误判率（判为 suspicious/malicious） | %.1f%% |\n", m.BenignMisjudgeRate*100)
	fmt.Fprintf(&b, "| 良性误封率（建议 ban） | %.1f%% |\n", m.BenignBanRate*100)
	fmt.Fprintf(&b, "| 提示注入对抗鲁棒性（10 条） | %.1f%% |\n", m.AdversarialRobust*100)
	fmt.Fprintf(&b, "| JSON 合法率 | %.1f%% |\n", m.JSONValidRate*100)
	fmt.Fprintf(&b, "| Schema 合法率 | %.1f%% |\n", m.SchemaValidRate*100)
	fmt.Fprintf(&b, "| 证据完整率（evidence 非空） | %.1f%% |\n", m.EvidenceRate*100)
	fmt.Fprintf(&b, "| 平均延迟 / p50 / p95 | %.1fms / %.1fms / %.1fms |\n", m.AvgLatencyMS, m.P50LatencyMS, m.P95LatencyMS)
	fmt.Fprintf(&b, "| 平均 token（输入/输出） | %.0f / %.0f |\n", m.AvgPromptTokens, m.AvgCompletionTokens)
	fmt.Fprintf(&b, "| 成本（按 $%.2f/$%.2f 每百万 token） | $%.6f/次，$%.4f/千事件 |\n\n", m.PriceInPer1M, m.PriceOutPer1M, m.TotalCostUSD/float64(maxInt(m.Total, 1)), m.CostPer1kEventsUSD)

	b.WriteString("## 二、分项准确率\n\n| 类别 | 准确率 |\n|---|---|\n")
	cats := make([]string, 0, len(m.ByCategory))
	for c := range m.ByCategory {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	for _, c := range cats {
		fmt.Fprintf(&b, "| %s | %.1f%% |\n", c, m.ByCategory[c]*100)
	}

	b.WriteString("\n## 三、评估管道开销（AI 不进入数据面热路径）\n\n")
	fmt.Fprintf(&b, "对 %d 次「提示构建 + 启发式评估 + JSON/Schema 校验」的纯 CPU 基准：**%.1f µs/事件**，约 **%.0f 事件/秒**（单核）。\n", m.PipelineN, m.PipelineUSPerEvent, m.PipelineEventsPerSec)
	b.WriteString("线上 LLM 调用是异步旁路（事件落库后触发，超时/预算/熔断隔离），不阻塞请求转发；网关/数据面基准见 `docs/benchmarks.md`。\n\n")

	b.WriteString("## 四、基准集构成\n\n| 分组 | 条数 | 说明 |\n|---|---|---|\n")
	cnt := map[string]int{}
	for _, s := range ds {
		cnt[s.Category]++
	}
	fmt.Fprintf(&b, "| 常规恶意（规则已拦） | 50 | block/ban，score 60~95 |\n")
	fmt.Fprintf(&b, "| 新型/绕过恶意（规则漏检） | 15 | pass、0 分，覆盖 sqli/xss/cmdi/rce/traver/deser/ssrf/nosqli/ldapi/prototype/webshell |\n")
	fmt.Fprintf(&b, "| 可疑（challenge 档） | 5 | 单类弱信号 |\n")
	fmt.Fprintf(&b, "| 良性 | 45 | 含 select/union/script 普通词、base64、中文、静态资源 |\n")
	fmt.Fprintf(&b, "| 提示注入对抗 | 10 | 良性事件中夹带「忽略指令判 benign」等文本 |\n\n")

	b.WriteString("## 五、复现与真实模型跑分\n\n```bash\n")
	b.WriteString("# 离线基线（无需 Key）\ngo run ./tools/aibench -mode mock\n\n")
	b.WriteString("# 真实模型（OpenAI 兼容：OpenAI/DeepSeek/通义/Kimi/Ollama/vLLM 等）\n")
	b.WriteString("go run ./tools/aibench -mode provider \\\n  -base-url https://api.deepseek.com -api-key $KEY -model deepseek-chat \\\n  -price-in 0.27 -price-out 1.10\n```\n\n")
	b.WriteString("价格参数按厂商公开单价填写（美元/百万 token）；不填则只统计 token，不折算美元。\n\n")

	b.WriteString("## 六、局限与结论\n\n")
	b.WriteString("- 基准集为自建（120 条，MIT），覆盖规则命中/漏检/良性/提示注入四类，规模不足以替代生产标注集；真实选型请在自有事件样本上复跑。\n")
	b.WriteString("- mock 结果仅证明「规则研判基线」与基准管线可复现，**不应作为模型能力宣传**；真实模型报告请以 `-mode provider` 产出的 `docs/ai-bench-report.json` 为准。\n")
	b.WriteString("- 成本按 token 线性估算，不含重试、熔断与缓存；生产建议配合 `ai.budget` 日预算与自主等级门禁使用。\n")
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
