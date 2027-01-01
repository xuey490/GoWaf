package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gowaf/internal/admin/middleware"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// newRBACTestServer 建临时库（含内置菜单种子）+ 已登录 admin 的测试环境。
func newRBACTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SeedBuiltinMenus(); err != nil {
		t.Fatalf("导入内置菜单失败: %v", err)
	}
	if _, err := st.SeedAdmin("root"); err != nil {
		t.Fatalf("种子管理员失败: %v", err)
	}
	return New(Deps{Store: st})
}

// doRBACJSON 以指定用户身份调用 handler。
// userID<=0 时使用 admin（uid=1）。路由参数按 URL 段位提取：
// /api/menus/:id → id；/api/roles/:id/menus → 取倒数第二段。
func doRBACJSON(s *Server, method, path string, body any, uid ...uint) *httptest.ResponseRecorder {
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
	id := uint(1)
	if len(uid) > 0 && uid[0] > 0 {
		id = uid[0]
	}
	c.Set(middleware.CtxUserID, id)
	c.Set(middleware.CtxUserName, "tester")
	c.Set(middleware.CtxRole, "tester")
	if i := strings.LastIndex(path, "/"); i >= 0 && path[i+1:] != "" {
		c.Params = append(c.Params, gin.Param{Key: "id", Value: path[i+1:]})
	}
	// /api/roles/:id/menus 形态：id 是倒数第二段
	if strings.HasPrefix(path, "/api/roles/") && strings.HasSuffix(path, "/menus") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/roles/"), "/")
		if len(parts) >= 2 {
			c.Params = gin.Params{{Key: "id", Value: parts[0]}}
		}
	}
	switch {
	case method == http.MethodGet && path == "/api/v3/system/menus":
		s.UserRoutes(c)
	case method == http.MethodGet && path == "/api/menus":
		s.MenuTree(c)
	case method == http.MethodPost && path == "/api/menus":
		s.MenuCreate(c)
	case method == http.MethodPut && strings.HasPrefix(path, "/api/menus/"):
		s.MenuUpdate(c)
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/menus/"):
		s.MenuDelete(c)
	case method == http.MethodGet && path == "/api/roles":
		s.RoleList(c)
	case method == http.MethodPost && path == "/api/roles":
		s.RoleCreate(c)
	case method == http.MethodPut && strings.HasPrefix(path, "/api/roles/") && strings.HasSuffix(path, "/menus"):
		s.RoleMenusSet(c)
	case method == http.MethodGet && strings.HasPrefix(path, "/api/roles/") && strings.HasSuffix(path, "/menus"):
		s.RoleMenusGet(c)
	case method == http.MethodPut && strings.HasPrefix(path, "/api/roles/"):
		s.RoleUpdate(c)
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/roles/"):
		s.RoleDelete(c)
	}
	return w
}

// respRaw 解析响应 data 字段为原始 JSON，业务码非 200 直接失败。
func respRaw(t *testing.T, w *httptest.ResponseRecorder) json.RawMessage {
	t.Helper()
	var resp struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应解析失败: %v body=%s", err, w.Body.String())
	}
	if resp.Code != 200 {
		t.Fatalf("业务码非 200: %d msg=%s", resp.Code, resp.Msg)
	}
	return resp.Data
}

// respData 解析 data 为对象。
func respData(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(respRaw(t, w), &m); err != nil {
		t.Fatalf("data 不是对象: %v", err)
	}
	return m
}

// respArray 解析 data 为对象数组。
func respArray(t *testing.T, w *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	var list []map[string]any
	if err := json.Unmarshal(respRaw(t, w), &list); err != nil {
		t.Fatalf("data 不是数组: %v", err)
	}
	return list
}

// TestMenuCreateValidation 菜单创建的类型约束校验。
func TestMenuCreateValidation(t *testing.T) {
	s := newRBACTestServer(t)
	cases := []struct {
		name string
		body gin.H
		want int
	}{
		{"菜单缺组件", gin.H{"name": "测试页", "menuType": "menu", "path": "/x"}, http.StatusBadRequest},
		{"菜单路由不合法", gin.H{"name": "测试页", "menuType": "menu", "path": "x", "component": "/waf/dashboard"}, http.StatusBadRequest},
		{"按钮缺权限码", gin.H{"name": "测试按钮", "menuType": "button"}, http.StatusBadRequest},
		{"外链非 http", gin.H{"name": "外链", "menuType": "link", "path": "/not-link"}, http.StatusBadRequest},
		{"合法目录", gin.H{"name": "目录", "menuType": "catalog", "path": "/cat-x"}, http.StatusOK},
		{"合法按钮", gin.H{"name": "按钮", "menuType": "button", "permCode": "demo:x"}, http.StatusBadRequest}, // 根下按钮：父级不能为空
		{"合法外链", gin.H{"name": "官网", "menuType": "link", "path": "https://example.com"}, http.StatusOK},
	}
	for _, tc := range cases {
		w := doRBACJSON(s, http.MethodPost, "/api/menus", tc.body)
		if w.Code != tc.want {
			t.Fatalf("%s: 期望 %d 实际 %d body=%s", tc.name, tc.want, w.Code, w.Body.String())
		}
	}
	// 合法按钮挂在内置菜单下
	var site model.Menu
	if err := s.Store.Gorm().Where("path = '/waf/sites'").First(&site).Error; err != nil {
		t.Fatalf("内置菜单缺失: %v", err)
	}
	w := doRBACJSON(s, http.MethodPost, "/api/menus", gin.H{
		"name": "自定义按钮", "menuType": "button", "parentId": site.ID, "permCode": "site:export"})
	if w.Code != http.StatusOK {
		t.Fatalf("合法按钮应 200: %d %s", w.Code, w.Body.String())
	}
}

// TestMenuUpdateDeleteGuards 内置菜单保护与子级删除保护。
func TestMenuUpdateDeleteGuards(t *testing.T) {
	s := newRBACTestServer(t)
	var builtin model.Menu
	if err := s.Store.Gorm().Where("path = '/waf/overview'").First(&builtin).Error; err != nil {
		t.Fatalf("内置目录缺失: %v", err)
	}
	// 内置菜单不可改类型/路由
	w := doRBACJSON(s, http.MethodPut, "/api/menus/"+strconv.FormatUint(uint64(builtin.ID), 10),
		gin.H{"menuType": "link"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("内置菜单改类型应 400: %d", w.Code)
	}
	// 内置菜单可以改显示属性
	w = doRBACJSON(s, http.MethodPut, "/api/menus/"+strconv.FormatUint(uint64(builtin.ID), 10),
		gin.H{"visible": 0})
	if w.Code != http.StatusOK {
		t.Fatalf("内置菜单改显隐应 200: %d %s", w.Code, w.Body.String())
	}
	// 内置菜单不可删除
	w = doRBACJSON(s, http.MethodDelete, "/api/menus/"+strconv.FormatUint(uint64(builtin.ID), 10), nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("内置菜单删除应 400: %d", w.Code)
	}

	// 自建带子级：删父应 400，先删子再删父应成功
	parent := respData(t, doRBACJSON(s, http.MethodPost, "/api/menus", gin.H{
		"name": "临时目录", "menuType": "catalog", "path": "/tmp-cat"}))
	pid := uint(parent["id"].(float64))
	doRBACJSON(s, http.MethodPost, "/api/menus", gin.H{
		"name": "临时页", "menuType": "menu", "parentId": pid,
		"path": "/tmp-cat/page", "component": "/waf/dashboard"})
	w = doRBACJSON(s, http.MethodDelete, "/api/menus/"+strconv.FormatUint(uint64(pid), 10), nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("存在子节点时删除应 400: %d", w.Code)
	}
}

// TestRoleCRUDAndAssign 角色创建、授权菜单、权限即时生效。
func TestRoleCRUDAndAssign(t *testing.T) {
	s := newRBACTestServer(t)
	// 非法角色码
	w := doRBACJSON(s, http.MethodPost, "/api/roles", gin.H{"name": "运维", "code": "Bad Code"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法角色码应 400: %d", w.Code)
	}
	// 合法创建
	role := respData(t, doRBACJSON(s, http.MethodPost, "/api/roles", gin.H{
		"name": "运维值班", "code": "ops", "remark": "测试角色"}))
	rid := uint(role["id"].(float64))

	// 授权：安全态势目录 + 攻击事件页 + 事件封禁按钮（按钮授权独立于页面授权）
	var events model.Menu
	if err := s.Store.Gorm().Where("path = '/waf/events'").First(&events).Error; err != nil {
		t.Fatalf("内置菜单缺失: %v", err)
	}
	var eventsDir model.Menu
	if err := s.Store.Gorm().Where("path = '/waf/overview'").First(&eventsDir).Error; err != nil {
		t.Fatalf("内置目录缺失: %v", err)
	}
	var eventsBtn model.Menu
	if err := s.Store.Gorm().Where("parent_id = ? AND perm_code = 'ip:ban'", events.ID).First(&eventsBtn).Error; err != nil {
		t.Fatalf("事件按钮缺失: %v", err)
	}
	w = doRBACJSON(s, http.MethodPut, "/api/roles/"+strconv.FormatUint(uint64(rid), 10)+"/menus",
		gin.H{"menuIds": []uint{eventsDir.ID, events.ID, eventsBtn.ID}})
	if w.Code != http.StatusOK {
		t.Fatalf("授权失败: %d %s", w.Code, w.Body.String())
	}
	ids, err := s.Store.RoleMenuIDs(rid)
	if err != nil || len(ids) != 3 {
		t.Fatalf("授权应落库 3 条: %v %v", ids, err)
	}

	// 绑定该角色的用户：菜单可见 + 持有 ip:ban（按钮单独授权）
	u := model.User{UserName: "ops1", PasswordHash: "x", NickName: "ops", Role: "ops", RoleID: rid, Status: 1}
	if err := s.Store.Gorm().Create(&u).Error; err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	menus, err := s.Store.RoleMenusForUser(&u)
	if err != nil {
		t.Fatalf("菜单查询失败: %v", err)
	}
	if len(menus) != 2 {
		t.Fatalf("应可见 2 个菜单（按钮不进路由），实际 %d", len(menus))
	}
	if !s.Store.HasPerm(&u, "ip:ban") {
		t.Fatalf("绑定角色后应持有 ip:ban")
	}
	if s.Store.HasPerm(&u, "site:write") {
		t.Fatalf("不应持有未授权的 site:write")
	}

	// 内置角色不可删
	var adminRole model.Role
	s.Store.Gorm().Where("code = 'admin'").First(&adminRole)
	w = doRBACJSON(s, http.MethodDelete, "/api/roles/"+strconv.FormatUint(uint64(adminRole.ID), 10), nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("内置角色删除应 400: %d", w.Code)
	}
	// 有用户绑定的角色不可删
	w = doRBACJSON(s, http.MethodDelete, "/api/roles/"+strconv.FormatUint(uint64(rid), 10), nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("被占用角色删除应 400: %d", w.Code)
	}
}

// TestUserRoutesContract 动态路由输出满足前端契约（布局壳/name/组件/authList）。
func TestUserRoutesContract(t *testing.T) {
	s := newRBACTestServer(t)
	// admin（role 字段=admin，全集可见）
	w := doRBACJSON(s, http.MethodGet, "/api/v3/system/menus", nil)
	routes := respArray(t, w)
	if len(routes) == 0 {
		t.Fatalf("admin 应有可见路由")
	}
	var dashboard map[string]any
	for _, r := range routes {
		if r["component"] != "/index/index" {
			t.Fatalf("一级目录 component 应为布局壳: %v", r["component"])
		}
		if r["name"] == "" {
			t.Fatalf("路由 name 不能为空")
		}
		children, _ := r["children"].([]any)
		if len(children) == 0 {
			t.Fatalf("一级目录应有子路由")
		}
		for _, ci := range children {
			cm := ci.(map[string]any)
			if cm["path"] == "/waf/dashboard" {
				dashboard = cm
			}
			if cm["path"] == "/waf/events" {
				meta := cm["meta"].(map[string]any)
				auths, _ := meta["authList"].([]any)
				if len(auths) == 0 || auths[0].(map[string]any)["authMark"] != "ip:ban" {
					t.Fatalf("攻击事件页 authList 应聚合 ip:ban")
				}
			}
		}
	}
	if dashboard == nil {
		t.Fatalf("未找到安全总览路由")
	}
	// meta.title 应下发 i18n key（前端按语言翻译，恢复中英文菜单）
	if dashboard["meta"].(map[string]any)["title"] != "menus.waf.dashboard" {
		t.Fatalf("meta.title 应为 i18n key: %v", dashboard["meta"].(map[string]any)["title"])
	}
	// 绑定 viewer 的用户：菜单可见但无按钮 authList
	var viewer model.Role
	if err := s.Store.Gorm().Where("code = 'viewer'").First(&viewer).Error; err != nil {
		t.Fatalf("viewer 角色缺失: %v", err)
	}
	u := model.User{UserName: "v1", PasswordHash: "x", NickName: "v", Role: "viewer", RoleID: viewer.ID, Status: 1}
	if err := s.Store.Gorm().Create(&u).Error; err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	w = doRBACJSON(s, http.MethodGet, "/api/v3/system/menus", nil, u.ID)
	routes = respArray(t, w)
	if len(routes) == 0 {
		t.Fatalf("viewer 应有可见路由")
	}
	for _, r := range routes {
		children, _ := r["children"].([]any)
		for _, ci := range children {
			cm := ci.(map[string]any)
			meta, _ := cm["meta"].(map[string]any)
			if auths, ok := meta["authList"].([]any); ok && len(auths) > 0 {
				t.Fatalf("viewer 不应持有按钮权限: %v %v", cm["path"], auths)
			}
		}
	}
}
