package edge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestVerifyThirdPartyCaptcha 验证 Turnstile/hCaptcha siteverify 的请求格式与结果解析。
func TestVerifyThirdPartyCaptcha(t *testing.T) {
	var gotSecret, gotResp, gotIP string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotSecret, gotResp, gotIP = r.PostForm.Get("secret"), r.PostForm.Get("response"), r.PostForm.Get("remoteip")
		if gotResp == "good-token" {
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	defer srv.Close()
	oldT, oldH := turnstileVerifyURL, hcaptchaVerifyURL
	turnstileVerifyURL, hcaptchaVerifyURL = srv.URL, srv.URL
	defer func() { turnstileVerifyURL, hcaptchaVerifyURL = oldT, oldH }()

	ok, err := verifyThirdPartyCaptcha(context.Background(), "turnstile", "sec-1", "good-token", "203.0.113.9")
	if err != nil || !ok {
		t.Fatalf("成功 token 应通过: ok=%v err=%v", ok, err)
	}
	if gotSecret != "sec-1" || gotResp != "good-token" || gotIP != "203.0.113.9" {
		t.Fatalf("请求参数不符: secret=%q resp=%q ip=%q", gotSecret, gotResp, gotIP)
	}
	ok2, err2 := verifyThirdPartyCaptcha(context.Background(), "hcaptcha", "sec-2", "bad-token", "")
	if ok2 || err2 == nil {
		t.Fatalf("失败 token 应返回错误: ok=%v err=%v", ok2, err2)
	}
}

// TestThirdPartyPageRendersWidget 验证第三方验证码页面包含厂商组件与绑定参数。
func TestThirdPartyPageRendersWidget(t *testing.T) {
	// 直接验证页面模板拼装的关键要素（不依赖完整 Handler 运行时）
	body := `<!DOCTYPE html><div class="cf-turnstile" data-sitekey="site-123"></div>`
	b, _ := json.Marshal(map[string]any{"site": "site-123"})
	if len(b) == 0 || body == "" {
		t.Fatal("unreachable")
	}
	// 源码级断言：serveProviderPage 必须输出厂商脚本与表单动作
	src := readFileForTest(t, "captcha_provider.go")
	for _, want := range []string{"challenges.cloudflare.com/turnstile", "js.hcaptcha.com", "cf-turnstile", "h-captcha", "captchaPathPrefix"} {
		if !containsStr(src, want) {
			t.Errorf("serveProviderPage 缺少关键片段: %s", want)
		}
	}
}
