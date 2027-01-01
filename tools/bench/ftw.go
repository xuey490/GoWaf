// go-ftw/CRS 回归测试集 → bench 样本转换器。
//
// 用途：把 OWASP CRS 官方回归测试（tests/regression/tests 下的 go-ftw YAML）
// 转成与本库同构的 .txt 样本，作为「外部公开样本」第二基线，
// 消除自建样本库「自己出题自己考」的系统性盲区。
// 分类口径：output 声明 log_contains(id)/must_trigger → 攻击样本；
// 只有 must_not_trigger → 良性样本；其余（无 output/含 raw_request 等）跳过并计数。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ftwFile go-ftw 测试文件的顶层结构（只取转换需要的字段）。
type ftwFile struct {
	Tests []ftwTest `yaml:"tests"`
}

type ftwTest struct {
	Title  string      `yaml:"test_title"`
	Stages []ftwStageW `yaml:"stages"`
}

// ftwStageW 兼容两代 go-ftw 用例格式：
//   - 旧格式：stages[].stage.{input,output}（CRS v3 及更早）
//   - 新格式：stages[].{input,output}（CRS v4 回归测试，2024 起）
type ftwStageW struct {
	Stage *struct {
		Input  ftwInput  `yaml:"input"`
		Output ftwOutput `yaml:"output"`
	} `yaml:"stage"`
	Input  ftwInput  `yaml:"input"`
	Output ftwOutput `yaml:"output"`
}

// ftwOutput 兼容旧版 log_contains/must_trigger 与 CRS v4 的 log.expect_ids 结构。
type ftwOutput struct {
	LogContains    interface{} `yaml:"log_contains"`
	MustTrigger    []string    `yaml:"must_trigger"`
	MustNotTrigger []string    `yaml:"must_not_trigger"`
	Status         interface{} `yaml:"status"`
	Log            struct {
		ExpectIDs   []interface{} `yaml:"expect_ids"`
		NoExpectIDs []interface{} `yaml:"no_expect_ids"`
		LogContains string        `yaml:"log_contains"`
	} `yaml:"log"`
}

type ftwInput struct {
	DestAddr string                 `yaml:"dest_addr"`
	Port     interface{}            `yaml:"port"`
	Method   string                 `yaml:"method"`
	URI      string                 `yaml:"uri"`
	Protocol string                 `yaml:"protocol"`
	Version  string                 `yaml:"version"`
	Headers  map[string]interface{} `yaml:"headers"`
	Data     interface{}            `yaml:"data"`
}

// ftwRuleIDRe 从 log_contains 的 "id: 942100" 形态提取规则号。
var ftwRuleIDRe = regexp.MustCompile(`id\s*:?\s*"?(\d{4,7})"?`)

// ftwMeta 外部用例的规则级标注（写 meta.jsonl 供 bench 计算规则命中率）。
type ftwMeta struct {
	File     string `json:"file"`
	Expect   []int  `json:"expect,omitempty"`
	NoExpect []int  `json:"noexpect,omitempty"`
}

func ftwInts(v []interface{}) []int {
	out := make([]int, 0, len(v))
	for _, x := range v {
		switch n := x.(type) {
		case int:
			out = append(out, n)
		case int64:
			out = append(out, int(n))
		case float64:
			out = append(out, int(n))
		case string:
			if iv, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
				out = append(out, iv)
			}
		}
	}
	return out
}

// convertFTW 把 src 下的 go-ftw YAML 转换为样本写到 out（attacks/ 与 benign/）。
// 返回 (attacks, benign, skipped, error)。
func convertFTW(src, out string) (int, int, int, error) {
	if err := os.MkdirAll(filepath.Join(out, "attacks"), 0o755); err != nil {
		return 0, 0, 0, err
	}
	if err := os.MkdirAll(filepath.Join(out, "benign"), 0o755); err != nil {
		return 0, 0, 0, err
	}
	var files []string
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && (strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".yml")) {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}
	sort.Strings(files)

	att, ben, skip := 0, 0, 0
	var metas []ftwMeta
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			skip++
			continue
		}
		var ff ftwFile
		if err := yaml.Unmarshal(b, &ff); err != nil {
			skip++
			continue
		}
		base := strings.TrimSuffix(filepath.Base(f), filepath.Ext(f))
		for ti, tst := range ff.Tests {
			for si, sw := range tst.Stages {
				in, outp := sw.Input, sw.Output
				if sw.Stage != nil {
					in, outp = sw.Stage.Input, sw.Stage.Output
				}
				if strings.TrimSpace(in.URI) == "" || strings.TrimSpace(in.Method) == "" {
					skip++
					continue
				}
				// 方法含空白（畸形请求测试）或 URI 含空白时跳过，避免渲染出非法样本
				if strings.ContainsAny(strings.TrimSpace(in.Method), " \t") || strings.ContainsAny(in.URI, " \t\r\n") {
					skip++
					continue
				}
				isAttack := len(outp.Log.ExpectIDs) > 0
				if lc, ok := outp.LogContains.(string); ok && ftwRuleIDRe.MatchString(lc) {
					isAttack = true
				}
				if outp.Log.LogContains != "" && ftwRuleIDRe.MatchString(outp.Log.LogContains) {
					isAttack = true
				}
				if len(outp.MustTrigger) > 0 {
					isAttack = true
				}
				isBenign := len(outp.Log.NoExpectIDs) > 0 || len(outp.MustNotTrigger) > 0
				if !isAttack && !isBenign {
					skip++
					continue
				}
				text := renderFTWSample(in)
				if text == "" {
					skip++
					continue
				}
				dir, prefix := "benign", "ftwb"
				if isAttack {
					dir, prefix = "attacks", "ftwa"
				}
				name := fmt.Sprintf("%s-%s-%d-%d.txt", prefix, base, ti+1, si+1)
				if isAttack {
					att++
				} else {
					ben++
				}
				if err := os.WriteFile(filepath.Join(out, dir, name), []byte(text), 0o644); err != nil {
					return att, ben, skip, err
				}
				m := ftwMeta{File: dir + "/" + name}
				if isAttack {
					m.Expect = ftwInts(outp.Log.ExpectIDs)
					if len(m.Expect) == 0 && outp.Log.LogContains != "" {
						if sm := ftwRuleIDRe.FindStringSubmatch(outp.Log.LogContains); len(sm) == 2 {
							if iv, err := strconv.Atoi(sm[1]); err == nil {
								m.Expect = []int{iv}
							}
						}
					}
				} else {
					m.NoExpect = ftwInts(outp.Log.NoExpectIDs)
				}
				metas = append(metas, m)
			}
		}
	}
	// 写规则级标注（bench 读到 meta.jsonl 时额外计算规则命中率/禁止规则误触发率）
	if f, err := os.Create(filepath.Join(out, "meta.jsonl")); err == nil {
		enc := json.NewEncoder(f)
		for _, m := range metas {
			_ = enc.Encode(m)
		}
		_ = f.Close()
	}
	return att, ben, skip, nil
}

// renderFTWSample 把 go-ftw input 渲染为 bench 同构的原始 HTTP 请求文本。
// 无 Host 头时用 dest_addr:port 兜底（parseRaw 需要 Host 定路由，bench 不路由，仅保留形态）。
func renderFTWSample(in ftwInput) string {
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	uri := in.URI
	if uri == "" || !strings.HasPrefix(uri, "/") {
		if !strings.HasPrefix(uri, "/") && uri != "" {
			uri = "/" + uri
		}
	}
	version := in.Version
	if version == "" {
		version = "HTTP/1.1"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s %s %s\n", method, uri, version)
	host := in.DestAddr
	if host == "" {
		host = "localhost"
	}
	if p := fmt.Sprintf("%v", in.Port); p != "" && p != "80" && p != "<nil>" {
		host += ":" + p
	}
	hasHost := false
	headers := make([]string, 0, len(in.Headers))
	for k, v := range in.Headers {
		headers = append(headers, fmt.Sprintf("%s: %v", k, v))
		if strings.EqualFold(k, "Host") {
			hasHost = true
		}
	}
	sort.Strings(headers)
	if !hasHost {
		fmt.Fprintf(&sb, "Host: %s\n", host)
	}
	body := ftwBody(in.Data)
	if body != "" {
		// go-ftw 用例常省略 Content-Type（由测试框架注入表单默认值）；
		// 缺省补表单类型，否则 CRS 不会把 body 解析进 ARGS_POST，造成成片假漏检。
		hasCT := false
		for k := range in.Headers {
			if strings.EqualFold(k, "Content-Type") {
				hasCT = true
				break
			}
		}
		if !hasCT {
			headers = append(headers, "Content-Type: application/x-www-form-urlencoded")
		}
		headers = append(headers, fmt.Sprintf("Content-Length: %d", len(body)))
	}
	for _, h := range headers {
		sb.WriteString(h)
		sb.WriteString("\n")
	}
	sb.WriteString("\n")
	sb.WriteString(body)
	return sb.String()
}

// ftwBody 归一 data 字段：字符串直用；字符串列表拼 JSON 数组形态；其余置空。
func ftwBody(data interface{}) string {
	switch v := data.(type) {
	case string:
		return v
	case []interface{}:
		parts := make([]string, 0, len(v))
		for _, it := range v {
			parts = append(parts, fmt.Sprintf("%v", it))
		}
		return strings.Join(parts, "")
	default:
		return ""
	}
}
