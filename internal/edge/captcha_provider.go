// 第三方验证码（Cloudflare Turnstile / hCaptcha）可选接入。
//
// 配置：guard.captcha.provider=turnstile|hcaptcha + site_key + secret_key。
// 流程：挑战页渲染厂商组件 → 提交时带厂商 token 与 IP 绑定令牌 t →
// 服务端调 siteverify 校验 → 通过则签发通行证；失败/网络异常回退内置算式验证码
// （不把访客直接拒之门外，也不依赖外网可用性）。
package edge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"gowaf/internal/runtime"
)

var (
	turnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	hcaptchaVerifyURL  = "https://api.hcaptcha.com/siteverify"
	captchaHTTPClient  = &http.Client{Timeout: 5 * time.Second}
)

// captchaProviderCfg 返回完整配置的第三方验证码（provider/siteKey/secretKey）。
// 未配置、provider=none 或 key 缺失时返回空串（走内置算式验证码）。
func (h *Handler) captchaProviderCfg() (provider, siteKey, secretKey string) {
	p := strings.ToLower(strings.TrimSpace(h.rt.Setting(runtime.KeyCaptchaProvider, "none")))
	if p != "turnstile" && p != "hcaptcha" {
		return "", "", ""
	}
	site := strings.TrimSpace(h.rt.Setting(runtime.KeyCaptchaSiteKey, ""))
	secret := strings.TrimSpace(h.rt.Setting(runtime.KeyCaptchaSecretKey, ""))
	if site == "" || secret == "" {
		return "", "", ""
	}
	return p, site, secret
}

// verifyThirdPartyCaptcha 调厂商 siteverify 校验 token（失败返回 error 由调用方回退）。
func verifyThirdPartyCaptcha(ctx context.Context, provider, secret, token, remoteIP string) (bool, error) {
	endpoint := turnstileVerifyURL
	if provider == "hcaptcha" {
		endpoint = hcaptchaVerifyURL
	}
	form := url.Values{}
	form.Set("secret", secret)
	form.Set("response", token)
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := captchaHTTPClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("siteverify HTTP %d", resp.StatusCode)
	}
	var out struct {
		Success    bool     `json:"success"`
		ErrorCodes []string `json:"error-codes"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return false, err
	}
	if !out.Success {
		return false, fmt.Errorf("siteverify rejected: %s", strings.Join(out.ErrorCodes, ","))
	}
	return true, nil
}

// serveProviderPage 渲染第三方验证码页面（Turnstile/hCaptcha 组件 + 表单）。
// 表单 GET 提交到 /.waf-captcha/verify：t=IP 绑定令牌、to=跳回地址、
// 厂商 token 由组件自动注入表单（cf-turnstile-response / h-captcha-response）。
func (h *Handler) serveProviderPage(w http.ResponseWriter, r *http.Request, ip netip.Addr, provider, siteKey, errText string) {
	token, _ := h.rt.Chall.CaptchaToken(ip.String(), time.Now())
	to := r.URL.Query().Get("to")
	if to == "" || !strings.HasPrefix(to, "/") {
		to = "/"
	}
	scriptURL := "https://challenges.cloudflare.com/turnstile/v0/api.js"
	widget := `<div class="cf-turnstile" data-sitekey="` + htmlEscape(siteKey) + `" data-theme="light"></div>`
	if provider == "hcaptcha" {
		scriptURL = "https://js.hcaptcha.com/1/api.js"
		widget = `<div class="h-captcha" data-sitekey="` + htmlEscape(siteKey) + `"></div>`
	}
	errLine := ""
	if errText != "" {
		errLine = `<div class="err">` + htmlEscape(errText) + `</div>`
	}
	body := `<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>安全验证</title>
<style>
body{font-family:-apple-system,"PingFang SC",sans-serif;background:#F6F8FB;color:#334155;
display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
.box{background:#fff;border:1px solid #E5E9F2;border-radius:12px;padding:36px 44px;text-align:center;
max-width:420px;box-shadow:0 4px 24px rgba(15,23,42,.06)}
h1{font-size:18px;margin:0 0 14px}.err{color:#DC2626;font-size:13px;min-height:18px;margin-bottom:10px}
button{font-size:15px;padding:8px 26px;margin-top:14px;border:0;border-radius:6px;background:#2563EB;color:#fff;cursor:pointer}
</style></head><body><div class="box">
<h1>请完成安全验证</h1>` + errLine + `
<form method="GET" action="` + captchaPathPrefix + `/verify" id="waf-captcha-core">
<input type="hidden" name="t" value="` + htmlEscape(token) + `">
<input type="hidden" name="to" value="` + htmlEscape(to) + `">
<input type="hidden" name="p" value="` + provider + `">
` + widget + `
<button type="submit">提交验证</button>
</form>
<script src="` + scriptURL + `" async defer></script>
</div></body></html>`
	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, body)
}

// verifyThirdParty 处理第三方验证码提交：校验 IP 绑定令牌与厂商 token。
// 通过签发通行证并跳回；失败回退内置算式验证码页（不直接拒绝）。
func (h *Handler) verifyThirdParty(w http.ResponseWriter, r *http.Request, ip netip.Addr, provider, secret string) {
	q := r.URL.Query()
	token := q.Get("t")
	to := q.Get("to")
	if to == "" || !strings.HasPrefix(to, "/") {
		to = "/"
	}
	tpToken := q.Get("cf-turnstile-response")
	if tpToken == "" {
		tpToken = q.Get("h-captcha-response")
	}
	if tpToken == "" || !h.rt.Chall.VerifyCaptchaToken(token, ip.String(), time.Now()) {
		h.serveCaptchaPage(w, r, ip, "验证信息缺失或已过期，请完成下方验证。")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	ok, err := verifyThirdPartyCaptcha(ctx, provider, secret, tpToken, ip.String())
	if err != nil || !ok {
		h.serveCaptchaPage(w, r, ip, "第三方验证未通过，请完成下方验证。")
		return
	}
	// 通过：签发与人机校验同一张通行证（30 分钟、绑定 IP）
	passToken := h.rt.Chall.Sign(ip.String(), time.Now())
	noStore(w)
	http.SetCookie(w, &http.Cookie{
		Name: h.rt.Chall.CookieName(), Value: passToken, Path: "/",
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: 1800,
	})
	http.Redirect(w, r, to, http.StatusFound)
}

// htmlEscape 轻量 HTML 转义（属性/文本节点通用）。
func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return r.Replace(s)
}
