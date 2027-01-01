package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gowaf/internal/admin/middleware"
	"gowaf/internal/config"
	"gowaf/internal/rulesync"
	"gowaf/internal/runtime"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// rpSecLangSample handler 测试用的最小 SecLang 包。
const rpSecLangSample = "# rulepacks handler test\nSecRule REQUEST_URI \"@contains /admin\" \"id:9002001,phase:1,deny,log\"\n"

// rpYAMLSample handler 测试用的最小 YAML 规则包（两条规则）。
const rpYAMLSample = `- id: hp-rule-a
  name: 订阅规则A
  category: sqli
  keywords: ["union select"]
- id: hp-rule-b
  name: 订阅规则B
  category: xss
  pattern: "<script>"
`

// newRulePackTestServer 临时库 + 最小 runtime + 已登录 admin 的测试环境。
// ReloadAfterImport 替换为空桩，避免单测做全量引擎重建。
func newRulePackTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	base := t.TempDir()
	st, err := store.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &config.Config{Storage: config.Storage{DSN: filepath.Join(base, "test.db")}}
	rt := &runtime.Runtime{Cfg: cfg, Store: st}
	oldReload := rulesync.ReloadAfterImport
	rulesync.ReloadAfterImport = func(r *runtime.Runtime) error { return nil }
	t.Cleanup(func() { rulesync.ReloadAfterImport = oldReload })
	return New(Deps{Store: st, RT: rt, Cfg: cfg})
}

// rpServe 起 httptest.Server 返回固定内容。
func rpServe(t *testing.T, content string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(content))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// rpDo 以 admin 身份调用 rulepacks handler；id 非空时注入路径参数。
func rpDo(s *Server, method, path, id string, body any) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Set(middleware.CtxUserID, uint(1))
	c.Set(middleware.CtxUserName, "root")
	c.Set(middleware.CtxRole, "admin")
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	switch {
	case method == http.MethodGet:
		s.RulePackList(c)
	case method == http.MethodPost && strings.HasSuffix(path, "/sync"):
		s.RulePackSync(c)
	case method == http.MethodPost:
		s.RulePackCreate(c)
	case method == http.MethodPut:
		s.RulePackUpdate(c)
	case method == http.MethodDelete:
		s.RulePackDelete(c)
	}
	return w
}

// rpBody 解析统一响应体。
func rpBody(t *testing.T, w *httptest.ResponseRecorder) (int, map[string]any) {
	t.Helper()
	var resp struct {
		Code int            `json:"code"`
		Msg  string         `json:"msg"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v body=%s", err, w.Body.String())
	}
	return resp.Code, resp.Data
}

// TestRulePackValidationAndCRUD 入参校验、重名拒绝、增删改查全链路。
func TestRulePackValidationAndCRUD(t *testing.T) {
	s := newRulePackTestServer(t)

	// 合法创建
	w := rpDo(s, "POST", "/api/rulepacks", "", map[string]any{
		"name": "My Feed", "sourceUrl": "https://example.com/rules.yaml",
		"sha256": strings.Repeat("AB", 32), "format": "yaml", "enabled": 1,
	})
	if w.Code != 200 {
		t.Fatalf("创建失败: %d %s", w.Code, w.Body.String())
	}
	code, data := rpBody(t, w)
	if code != 200 || data["row"] == nil {
		t.Fatalf("响应缺少 row: %s", w.Body.String())
	}

	// 重名拒绝（409）
	w = rpDo(s, "POST", "/api/rulepacks", "", map[string]any{
		"name": "My Feed", "sourceUrl": "https://example.com/x.yaml", "format": "yaml",
	})
	if w.Code != 409 {
		t.Fatalf("重名应 409: %d %s", w.Code, w.Body.String())
	}

	// 非法入参逐一 400
	badCases := []map[string]any{
		{"name": " ", "sourceUrl": "https://e.com/a", "format": "yaml"},                     // 名称为空
		{"name": strings.Repeat("名", 65), "sourceUrl": "https://e.com/a", "format": "yaml"}, // 名称超长
		{"name": "x", "sourceUrl": "ftp://e.com/a", "format": "yaml"},                       // 非法协议
		{"name": "x", "sourceUrl": "https://e.com/a", "sha256": "abc", "format": "yaml"},    // 摘要非 64 hex
		{"name": "x", "sourceUrl": "https://e.com/a", "format": "xml"},                      // 未知格式
		{"name": "x", "sourceUrl": "https://e.com/a", "format": "yaml", "enabled": 2},       // enabled 越界
	}
	for i, bc := range badCases {
		w = rpDo(s, "POST", "/api/rulepacks", "", bc)
		if w.Code != 400 {
			t.Fatalf("非法入参 #%d 应 400: %d %s", i, w.Code, w.Body.String())
		}
	}

	// 列表
	w = rpDo(s, "GET", "/api/rulepacks", "", nil)
	_, data = rpBody(t, w)
	list, _ := data["list"].([]any)
	if len(list) != 1 {
		t.Fatalf("列表应有 1 条: %s", w.Body.String())
	}

	// 更新：sha256 大写入小、enabled 关闭
	w = rpDo(s, "PUT", "/api/rulepacks/1", "1", map[string]any{
		"name": "My Feed", "sourceUrl": "https://example.com/rules2.yaml",
		"sha256": strings.Repeat("cd", 32), "format": "yaml", "enabled": 0,
	})
	if w.Code != 200 {
		t.Fatalf("更新失败: %d %s", w.Code, w.Body.String())
	}
	var row model.RulePack
	if err := s.Store.Gorm().First(&row, 1).Error; err != nil {
		t.Fatalf("读订阅失败: %v", err)
	}
	if row.SHA256 != strings.Repeat("cd", 32) || row.Enabled != 0 {
		t.Fatalf("更新未落库: %+v", row)
	}

	// 更新不存在的订阅
	w = rpDo(s, "PUT", "/api/rulepacks/999", "999", map[string]any{
		"name": "x", "sourceUrl": "https://e.com/a", "format": "yaml",
	})
	if w.Code != 400 {
		t.Fatalf("更新不存在应 400: %d", w.Code)
	}

	// 删除与再删
	w = rpDo(s, "DELETE", "/api/rulepacks/1", "1", nil)
	if w.Code != 200 {
		t.Fatalf("删除失败: %d %s", w.Code, w.Body.String())
	}
	w = rpDo(s, "DELETE", "/api/rulepacks/1", "1", nil)
	if w.Code != 400 {
		t.Fatalf("重复删除应 400: %d", w.Code)
	}
}

// TestRulePackSyncEndpoint 立即同步端点：真实下载 httptest 内容并导入。
func TestRulePackSyncEndpoint(t *testing.T) {
	s := newRulePackTestServer(t)
	srv := rpServe(t, rpSecLangSample)

	w := rpDo(s, "POST", "/api/rulepacks", "", map[string]any{
		"name": "Sync Feed", "sourceUrl": srv.URL,
		"format": "seclang", "enabled": 1,
	})
	if w.Code != 200 {
		t.Fatalf("创建失败: %d %s", w.Code, w.Body.String())
	}

	w = rpDo(s, "POST", "/api/rulepacks/1/sync", "1", nil)
	if w.Code != 200 {
		t.Fatalf("同步失败: %d %s", w.Code, w.Body.String())
	}
	_, data := rpBody(t, w)
	if ok, _ := data["ok"].(bool); !ok {
		t.Fatalf("同步应成功: %s", w.Body.String())
	}
	if imp, _ := data["imported"].(float64); int(imp) != 1 {
		t.Fatalf("imported 应为 1: %s", w.Body.String())
	}

	// 已导入 seclang 包
	var n int64
	s.Store.Gorm().Model(&model.SeclangPackage{}).Count(&n)
	if n != 1 {
		t.Fatalf("seclang_packages 应有 1 行, 实际 %d", n)
	}

	// 不存在的订阅 ID
	w = rpDo(s, "POST", "/api/rulepacks/999/sync", "999", nil)
	if w.Code != 400 {
		t.Fatalf("不存在的订阅应 400: %d", w.Code)
	}
}

// TestRulePackCreateSyncNow 创建时 syncNow=true：保存后立即同步并回带结果。
func TestRulePackCreateSyncNow(t *testing.T) {
	s := newRulePackTestServer(t)
	srv := rpServe(t, rpYAMLSample)

	w := rpDo(s, "POST", "/api/rulepacks", "", map[string]any{
		"name": "Feed Now", "sourceUrl": srv.URL, "format": "yaml",
		"enabled": 1, "syncNow": true,
	})
	if w.Code != 200 {
		t.Fatalf("创建失败: %d %s", w.Code, w.Body.String())
	}
	_, data := rpBody(t, w)
	syncRes, _ := data["sync"].(map[string]any)
	if syncRes == nil {
		t.Fatalf("syncNow 响应缺少 sync: %s", w.Body.String())
	}
	if ok, _ := syncRes["ok"].(bool); !ok {
		t.Fatalf("同步应成功: %s", w.Body.String())
	}
	if imp, _ := syncRes["imported"].(float64); int(imp) != 2 {
		t.Fatalf("imported 应为 2: %s", w.Body.String())
	}

	// 两条规则已入库
	var n int64
	s.Store.Gorm().Model(&model.Rule{}).Where("source = ?", "imported").Count(&n)
	if n != 2 {
		t.Fatalf("rules 应有 2 条, 实际 %d", n)
	}
}
