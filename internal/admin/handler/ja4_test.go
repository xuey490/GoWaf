package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// newJa4TestServer 建临时库的 JA4 测试服务器（Reload 回调为 nil，写后跳过热加载）。
func newJa4TestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	st, err := store.Open(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return New(Deps{Store: st})
}

// newJa4TestRouter 注册被测路由（无鉴权中间件：权限在路由层挂，handler 不自检）。
func newJa4TestRouter(s *Server) *gin.Engine {
	r := gin.New()
	g := r.Group("/api/ja4")
	g.GET("/rules", s.Ja4RuleList)
	g.POST("/rules", s.Ja4RuleCreate)
	g.PUT("/rules/:fingerprint", s.Ja4RuleUpdate)
	g.DELETE("/rules/:fingerprint", s.Ja4RuleDelete)
	g.POST("/ban", s.Ja4BanByFingerprint)
	r.GET("/api/audit/export", s.AuditExport)
	return r
}

// ja4Do 以 JSON 体发起请求并返回记录器。
func ja4Do(r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

// ja4Count 查当前规则总数。
func ja4Count(t *testing.T, s *Server) int64 {
	t.Helper()
	var n int64
	if err := s.Store.Gorm().Model(&model.Ja4Rule{}).Count(&n).Error; err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	return n
}

func TestJa4RuleCRUD(t *testing.T) {
	s := newJa4TestServer(t)
	r := newJa4TestRouter(s)

	// 新增
	w := ja4Do(r, http.MethodPost, "/api/ja4/rules", map[string]any{
		"fingerprint": "t13d1516h2_8daaf6152771_b186095c22b2",
		"category":    "script", "action": "block", "remark": "python-requests", "enabled": 1,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("新增状态码 = %d body=%s", w.Code, w.Body.String())
	}
	if ja4Count(t, s) != 1 {
		t.Fatalf("新增后规则数应为 1")
	}

	// 大写指纹自动转小写入库（不同指纹，验证归一化）
	w = ja4Do(r, http.MethodPost, "/api/ja4/rules", map[string]any{
		"fingerprint": "T13D1516H2_000000000002_000000000002", "action": "allow",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("大写指纹新增应成功(转小写), got %d: %s", w.Code, w.Body.String())
	}
	var lower model.Ja4Rule
	if err := s.Store.Gorm().Where("fingerprint = ?", "t13d1516h2_000000000002_000000000002").First(&lower).Error; err != nil {
		t.Fatalf("大写指纹应转小写入库: %v", err)
	}

	// 修改 action
	w = ja4Do(r, http.MethodPut, "/api/ja4/rules/t13d1516h2_8daaf6152771_b186095c22b2", map[string]any{"action": "observe"})
	if w.Code != http.StatusOK {
		t.Fatalf("修改状态码 = %d body=%s", w.Code, w.Body.String())
	}
	var row model.Ja4Rule
	if err := s.Store.Gorm().Where("fingerprint = ?", "t13d1516h2_8daaf6152771_b186095c22b2").First(&row).Error; err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if row.Action != "observe" {
		t.Fatalf("修改后 action = %s, 期望 observe", row.Action)
	}

	// 删除
	w = ja4Do(r, http.MethodDelete, "/api/ja4/rules/t13d1516h2_8daaf6152771_b186095c22b2", nil)
	if w.Code != http.StatusOK || ja4Count(t, s) != 1 {
		t.Fatalf("删除失败: code=%d count=%d", w.Code, ja4Count(t, s))
	}
	// 验证剩下的是大写转小写的那条
	w = ja4Do(r, http.MethodDelete, "/api/ja4/rules/t13d1516h2_000000000002_000000000002", nil)
	if w.Code != http.StatusOK || ja4Count(t, s) != 0 {
		t.Fatalf("小写化规则应可删: code=%d count=%d", w.Code, ja4Count(t, s))
	}
	// 删除不存在
	w = ja4Do(r, http.MethodDelete, "/api/ja4/rules/t13d1516h2_8daaf6152771_000000000000", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("删除不存在应 404, got %d", w.Code)
	}
}

func TestJa4Validation(t *testing.T) {
	s := newJa4TestServer(t)
	r := newJa4TestRouter(s)

	// 指纹格式错误
	w := ja4Do(r, http.MethodPost, "/api/ja4/rules", map[string]any{"fingerprint": "bad_fp"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("坏指纹应 400, got %d", w.Code)
	}
	// action 非法
	w = ja4Do(r, http.MethodPost, "/api/ja4/rules", map[string]any{
		"fingerprint": "t13d1516h2_8daaf6152771_b186095c22b2", "action": "drop",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法 action 应 400, got %d", w.Code)
	}
	// category 非法
	w = ja4Do(r, http.MethodPost, "/api/ja4/rules", map[string]any{
		"fingerprint": "t13d1516h2_8daaf6152771_b186095c22b2", "category": "alien",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法 category 应 400, got %d", w.Code)
	}
	// 重复指纹
	_ = s.Store.Gorm().Create(&model.Ja4Rule{Fingerprint: "t13d1516h2_8daaf6152771_b186095c22b2", Action: "block", Enabled: 1})
	w = ja4Do(r, http.MethodPost, "/api/ja4/rules", map[string]any{
		"fingerprint": "t13d1516h2_8daaf6152771_b186095c22b2",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("重复指纹应 400, got %d", w.Code)
	}
}

func TestJa4BanByFingerprint(t *testing.T) {
	s := newJa4TestServer(t)
	r := newJa4TestRouter(s)

	// 新指纹一键封禁：source=event / action=block
	w := ja4Do(r, http.MethodPost, "/api/ja4/ban", map[string]any{
		"fingerprint": "t13d1516h2_8daaf6152771_000000000001", "remark": "来自事件页",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("封禁状态码 = %d body=%s", w.Code, w.Body.String())
	}
	var row model.Ja4Rule
	if err := s.Store.Gorm().Where("fingerprint = ?", "t13d1516h2_8daaf6152771_000000000001").First(&row).Error; err != nil {
		t.Fatalf("封禁后应可查到: %v", err)
	}
	if row.Action != "block" || row.Source != "event" || row.Enabled != 1 {
		t.Fatalf("封禁字段不符: action=%s source=%s enabled=%d", row.Action, row.Source, row.Enabled)
	}

	// 已有 allow 规则被改为 block
	_ = s.Store.Gorm().Create(&model.Ja4Rule{Fingerprint: "t13d1516h2_8daaf6152771_000000000002", Action: "allow", Source: "manual", Enabled: 1})
	w = ja4Do(r, http.MethodPost, "/api/ja4/ban", map[string]any{"fingerprint": "t13d1516h2_8daaf6152771_000000000002"})
	if w.Code != http.StatusOK {
		t.Fatalf("二次封禁状态码 = %d", w.Code)
	}
	// 复用 dest 结构体会让 GORM 把其主键并进条件，必须重置后再查
	row = model.Ja4Rule{}
	if err := s.Store.Gorm().Where("fingerprint = ?", "t13d1516h2_8daaf6152771_000000000002").First(&row).Error; err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if row.Action != "block" || row.Source != "event" {
		t.Fatalf("allow 规则应改 block/event: action=%s source=%s", row.Action, row.Source)
	}
}

func TestAuditExport(t *testing.T) {
	s := newJa4TestServer(t)
	r := newJa4TestRouter(s)

	now := store.NowMS()
	rows := []model.AuditLog{
		{TS: now - 10000, Operator: "root", ClientIP: "127.0.0.1", Action: "create", Object: "site", ObjectID: "1", Result: "ok"},
		{TS: now - 5000, Operator: "root", ClientIP: "127.0.0.1", Action: "update", Object: "rule", ObjectID: "7", Result: "ok"},
	}
	if err := s.Store.Gorm().Create(&rows).Error; err != nil {
		t.Fatalf("种子审计失败: %v", err)
	}

	w := ja4Do(r, http.MethodGet, "/api/audit/export", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("导出状态码 = %d", w.Code)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "\xEF\xBB\xBF") {
		t.Fatalf("导出应带 UTF-8 BOM")
	}
	for _, want := range []string{"操作人", "root", "create", "update"} {
		if !strings.Contains(body, want) {
			t.Fatalf("导出内容缺 %q: %s", want, body)
		}
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("应为附件下载")
	}

	// from 过滤：只含最近一条
	w = ja4Do(r, http.MethodGet, "/api/audit/export?from="+itoa64(now-6000), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("过滤导出状态码 = %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "\"create\"") {
		t.Fatalf("from 过滤后不应包含较早记录")
	}
}

// itoa64 int64 转十进制字符串（测试辅助）。
func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
