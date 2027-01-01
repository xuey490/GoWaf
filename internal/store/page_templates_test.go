package store

import (
	"path/filepath"
	"strings"
	"testing"

	"gowaf/internal/store/model"
)

// TestPageTemplateMigration 验证迁移 016 写入四类页面模板范例：
// 非空、≤4096 字节、包含渲染所需挂载点/占位符（挑战页 id="tip"、验证码页 id="waf-captcha-core"）。
func TestPageTemplateMigration(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "tpl.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	keys := []string{
		"page.challenge_html", "page.captcha_html", "page.waiting_html", "page.error502_html",
	}
	vals := map[string]string{}
	for _, k := range keys {
		var row model.Setting
		if err := st.Gorm().Where("key = ?", k).First(&row).Error; err != nil {
			t.Fatalf("缺少模板设置 %s: %v", k, err)
		}
		if strings.TrimSpace(row.Value) == "" {
			t.Fatalf("模板 %s 为空", k)
		}
		if len(row.Value) > 4096 {
			t.Fatalf("模板 %s 超过 4096 字节: %d", k, len(row.Value))
		}
		vals[k] = row.Value
	}
	if !strings.Contains(vals["page.challenge_html"], `id="tip"`) || !strings.Contains(vals["page.challenge_html"], "{{core}}") {
		t.Fatal("挑战页模板缺少 id=\"tip\" 或 {{core}} 挂载点")
	}
	if !strings.Contains(vals["page.captcha_html"], `id="waf-captcha-core"`) || !strings.Contains(vals["page.captcha_html"], "{{core}}") {
		t.Fatal("验证码页模板缺少 id=\"waf-captcha-core\" 或 {{core}} 挂载点")
	}
	if !strings.Contains(vals["page.waiting_html"], "</body>") {
		t.Fatal("等候室模板缺少 </body>（自动刷新脚本注入点）")
	}
	for _, ph := range []string{"{{status}}", "{{site}}", "{{reqid}}", "{{reason}}"} {
		if !strings.Contains(vals["page.error502_html"], ph) {
			t.Fatalf("502 模板缺少占位符 %s", ph)
		}
	}
}
