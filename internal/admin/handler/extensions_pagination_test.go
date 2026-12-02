package handler

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"gowaf/internal/store/model"
)

// TestExtensionListPagination 验证 Bot 策略、蜜罐路径、缓存规则三个列表
// 都按 current/size 返回分页结构，而不是一次性返回全部数据。
func TestExtensionListPagination(t *testing.T) {
	s, _ := newUsersTestServer(t)

	// 每张表 25 条，足够覆盖「第二页 10 条」的场景
	for i := 0; i < 25; i++ {
		if err := s.Store.Gorm().Create(&model.BotPolicy{
			Name: fmt.Sprintf("bot-%02d", i), Pattern: "test", Enabled: 1,
		}).Error; err != nil {
			t.Fatalf("造 Bot 策略失败: %v", err)
		}
		if err := s.Store.Gorm().Create(&model.BotHoneypot{
			Path: fmt.Sprintf("/honeypot-%02d", i), Enabled: 1,
		}).Error; err != nil {
			t.Fatalf("造蜜罐失败: %v", err)
		}
		if err := s.Store.Gorm().Create(&model.CacheRule{
			Name: fmt.Sprintf("cache-%02d", i), Kind: "suffix", Pattern: ".css",
			TTLSeconds: 300, Priority: 100, Enabled: 1,
		}).Error; err != nil {
			t.Fatalf("造缓存规则失败: %v", err)
		}
	}

	cases := []struct {
		name string
		path string
		fn   func(*gin.Context)
	}{
		{"bot", "/api/bots?current=2&size=10", s.BotList},
		{"honeypot", "/api/bot-honeypots?current=2&size=10", s.HoneypotList},
		{"cache-rule", "/api/cache/rules?current=2&size=10", s.CacheRuleList},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", tc.path, nil)
		tc.fn(c)

		var body struct {
			Code int `json:"code"`
			Data struct {
				Records []json.RawMessage `json:"records"`
				List    []json.RawMessage `json:"list"`
				Current int               `json:"current"`
				Size    int               `json:"size"`
				Total   int64             `json:"total"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s 响应解析失败: %v", tc.name, err)
		}
		if body.Code != 200 {
			t.Fatalf("%s 返回业务码 %d: %s", tc.name, body.Code, w.Body.String())
		}
		if body.Data.Total != 25 || len(body.Data.Records) != 10 ||
			body.Data.Current != 2 || body.Data.Size != 10 {
			t.Fatalf("%s 分页不符: total=%d records=%d current=%d size=%d",
				tc.name, body.Data.Total, len(body.Data.Records), body.Data.Current, body.Data.Size)
		}
		// 兼容旧版内嵌前端：list 字段也必须存在
		if len(body.Data.List) != 10 {
			t.Fatalf("%s 兼容字段 list 缺失或数量不符: %d", tc.name, len(body.Data.List))
		}
	}
}
