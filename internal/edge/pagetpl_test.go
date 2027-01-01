package edge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gowaf/internal/runtime"
	"gowaf/internal/store"
)

// upsertSetting 写/改一条设置并触发 Reload，模拟控制台保存设置链路。
// 参数 st：存储；参数 rt：运行时；参数 key/value：设置键值。
// 无返回值；失败直接 Fatal。
func upsertSetting(t *testing.T, st *store.Store, rt *runtime.Runtime, key, value string) {
	t.Helper()
	const sql = "INSERT INTO settings (\"key\", value, version, updated_at) VALUES (?, ?, 1, ?) " +
		"ON CONFLICT(\"key\") DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at"
	if err := st.Gorm().Exec(sql, key, value, store.NowMS()).Error; err != nil {
		t.Fatalf("写设置失败: %v", err)
	}
	if err := rt.Reload(context.Background()); err != nil {
		t.Fatalf("重载失败: %v", err)
	}
}

// TestRenderTemplatedPage 统一渲染器：空模板/超长模板回退，占位符替换与转义。
func TestRenderTemplatedPage(t *testing.T) {
	fallback := "<html>builtin</html>"
	if got := renderTemplatedPage("", fallback, 403, "x", "r", "s"); got != fallback {
		t.Fatal("空模板应回退 fallback")
	}
	long := strings.Repeat("x", maxCustomPageBytes+1)
	if got := renderTemplatedPage(long, fallback, 403, "x", "r", "s"); got != fallback {
		t.Fatal("超 4096 字节的模板应回退 fallback")
	}
	out := renderTemplatedPage("<b>{{status}}</b><i>{{reason}}</i><u>{{reqid}}</u><em>{{site}}</em>",
		fallback, 403, "命中<b>", "r&1", "s<ite>")
	if !strings.Contains(out, "<b>403</b>") {
		t.Fatalf("状态码未替换: %s", out)
	}
	if !strings.Contains(out, "命中&lt;b&gt;") || !strings.Contains(out, "r&amp;1") || !strings.Contains(out, "s&lt;ite&gt;") {
		t.Fatalf("占位值未 HTML 转义: %s", out)
	}
}

// TestHasNodeID 挂载点检测的三种写法。
func TestHasNodeID(t *testing.T) {
	htmlText := `<div id="tip">x</div>`
	if !hasNodeID(htmlText, "tip") || !hasNodeID("<p id='tip'>", "tip") || !hasNodeID("<p id=tip>", "tip") {
		t.Fatal("三种引号写法都应命中")
	}
	if hasNodeID(htmlText, "tip2") || hasNodeID("", "tip") {
		t.Fatal("缺失或空文本不应命中")
	}
}

// TestInjectCore 功能段注入：标记原位替换 → </body> 前插入 → 无处可插回内置。
func TestInjectCore(t *testing.T) {
	if got := injectCore("a{{core}}b", "CORE", "builtin"); got != "aCOREb" {
		t.Fatalf("标记应原位替换: %s", got)
	}
	if got := injectCore("<body>x</body>", "CORE", "builtin"); got != "<body>xCORE</body>" {
		t.Fatalf("无标记应插到 </body> 前: %s", got)
	}
	if got := injectCore("no body", "CORE", "builtin"); got != "builtin" {
		t.Fatalf("无 </body> 应回内置: %s", got)
	}
}

// TestChallengePageTemplating 挑战页：内置页含进度挂载点与固定脚本；
// 自定义外壳合法时只换外壳、脚本仍在；缺挂载点/超长回内置。
func TestChallengePageTemplating(t *testing.T) {
	h, _, st := observeHarness(t)
	w := httptest.NewRecorder()
	w.Header().Set("X-Request-ID", "req-1")
	r := httptest.NewRequest(http.MethodGet, "http://demo.example.com/", nil)

	builtin := h.challengePage(w, r, `"tok"`, `"to"`, `"pass"`)
	if !hasNodeID(builtin, "tip") || !strings.Contains(builtin, "zerosOf") || strings.Contains(builtin, "{{core}}") {
		t.Fatalf("内置挑战页应含 tip 挂载点与固定脚本且无残留标记: %s", builtin[:120])
	}

	upsertSetting(t, st, h.rt, runtime.KeyPageChallengeHTML,
		`<html><body><h1>自定义安全校验</h1><p id="tip"></p>{{core}}</body></html>`)
	out := h.challengePage(w, r, `"tok"`, `"to"`, `"pass"`)
	if !strings.Contains(out, "自定义安全校验") {
		t.Fatalf("自定义外壳未生效: %s", out[:160])
	}
	if !strings.Contains(out, "zerosOf") || strings.Contains(out, "{{core}}") {
		t.Fatalf("固定脚本必须保留且标记须被替换: %s", out[:160])
	}

	upsertSetting(t, st, h.rt, runtime.KeyPageChallengeHTML, `<html><body>无挂载点</body></html>`)
	if got := h.challengePage(w, r, `"tok"`, `"to"`, `"pass"`); !strings.Contains(got, "正在进行安全校验") {
		t.Fatal("缺 tip 挂载点的模板应回退内置页")
	}

	upsertSetting(t, st, h.rt, runtime.KeyPageChallengeHTML, strings.Repeat("x", 5000))
	if got := h.challengePage(w, r, `"tok"`, `"to"`, `"pass"`); !strings.Contains(got, "正在进行安全校验") {
		t.Fatal("超长模板应回退内置页")
	}
}

// TestCaptchaPageTemplating 验证码页：内置页含换证表单；自定义外壳须带
// id="waf-captcha-core" 挂载点，缺者回内置。
func TestCaptchaPageTemplating(t *testing.T) {
	h, _, st := observeHarness(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "http://demo.example.com/.waf-captcha/", nil)

	builtin := h.captchaPage(w, r, "c3Zn", "tok", "/to", "")
	if !strings.Contains(builtin, "/.waf-captcha/verify") || !strings.Contains(builtin, `value="tok"`) {
		t.Fatal("内置验证码页应含固定表单与现签令牌")
	}

	upsertSetting(t, st, h.rt, runtime.KeyPageCaptchaHTML,
		`<html><body><h1>自定义验证</h1><div id="waf-captcha-core"></div></body></html>`)
	out := h.captchaPage(w, r, "c3Zn", "tok", "/to", "")
	if !strings.Contains(out, "自定义验证") || !strings.Contains(out, "/.waf-captcha/verify") {
		t.Fatalf("自定义外壳+固定表单应同时存在: %s", out[:160])
	}

	upsertSetting(t, st, h.rt, runtime.KeyPageCaptchaHTML, `<html><body>没有挂载点</body></html>`)
	if got := h.captchaPage(w, r, "c3Zn", "tok", "/to", ""); !strings.Contains(got, "请完成安全验证") {
		t.Fatal("缺挂载点的模板应回退内置页")
	}
}

// TestWaitingPageTemplating 等候页：内置页自带 meta refresh；自定义外壳
// 追加固定刷新脚本；超长模板回内置。
func TestWaitingPageTemplating(t *testing.T) {
	h, _, st := observeHarness(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "http://observe.example.com/", nil)
	route := h.rt.Router().Match("observe.example.com")
	if route == nil {
		t.Fatal("路由缺失")
	}

	// 新库默认已由迁移 016 写入示例模板；清空后验证内置页回退
	upsertSetting(t, st, h.rt, runtime.KeyPageWaitingHTML, "")
	if builtin := h.waitingPage(w, r, route, 3); !strings.Contains(builtin, "http-equiv=\"refresh\"") {
		t.Fatal("内置等候页应含 meta refresh")
	}

	upsertSetting(t, st, h.rt, runtime.KeyPageWaitingHTML, `<html><body><h1>自定义排队页</h1></body></html>`)
	out := h.waitingPage(w, r, route, 3)
	if !strings.Contains(out, "自定义排队页") || !strings.Contains(out, "setTimeout(function(){location.reload();},3000)") {
		t.Fatalf("自定义外壳必须叠加固定刷新脚本: %s", out[:200])
	}

	upsertSetting(t, st, h.rt, runtime.KeyPageWaitingHTML, strings.Repeat("x", 5000))
	if got := h.waitingPage(w, r, route, 3); !strings.Contains(got, "http-equiv=\"refresh\"") {
		t.Fatal("超长模板应回内置页")
	}
}

// TestDefaultPageTemplatesRender 验证迁移 016 写入的默认模板可被四类页面正常渲染
// （挂载点/功能脚本注入/占位符替换均生效），避免“模板有值但页面白屏”。
func TestDefaultPageTemplatesRender(t *testing.T) {
	h, _, _ := observeHarness(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "http://observe.example.com/", nil)
	route := h.rt.Router().Match("observe.example.com")
	if route == nil {
		t.Fatal("路由缺失")
	}
	// 等候室：默认模板 + 自动刷新脚本
	if out := h.waitingPage(w, r, route, 3); !strings.Contains(out, "当前访问人数较多") || !strings.Contains(out, "location.reload()") {
		t.Fatalf("默认等候室模板渲染异常: %.120s", out)
	}
	// 挑战页：默认模板 + 功能脚本注入（含 PoW 脚本与 id="tip"）
	if out := h.challengePage(w, r, `"tok"`, `"/"`, `"/.waf-pass"`); !strings.Contains(out, `id="tip"`) || !strings.Contains(out, "sha256hex") {
		t.Fatalf("默认挑战页模板渲染异常: %.120s", out)
	}
	// 验证码页：默认模板 + 表单段注入
	if out := h.captchaPage(w, r, "c3Zn", "tok", "/", ""); !strings.Contains(out, `id="waf-captcha-core"`) || !strings.Contains(out, "/.waf-captcha/verify") {
		t.Fatalf("默认验证码页模板渲染异常: %.120s", out)
	}
}
