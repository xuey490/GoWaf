package store_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// newRBACStoreForTest 打开临时库并导入内置菜单种子。
func newRBACStoreForTest(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "waf.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SeedBuiltinMenus(); err != nil {
		t.Fatalf("导入内置菜单失败: %v", err)
	}
	return st
}

// countMenus 统计菜单总数。
func countMenus(t *testing.T, st *store.Store) int64 {
	t.Helper()
	var n int64
	if err := st.Gorm().Model(&model.Menu{}).Count(&n).Error; err != nil {
		t.Fatalf("统计菜单失败: %v", err)
	}
	return n
}

// roleByCode 按角色码取角色。
func roleByCode(t *testing.T, st *store.Store, code string) model.Role {
	t.Helper()
	var r model.Role
	if err := st.Gorm().Where("code = ?", code).First(&r).Error; err != nil {
		t.Fatalf("角色 %s 不存在: %v", code, err)
	}
	return r
}

// TestRBACMigrationSeedsRoles 迁移应创建内置角色并把存量用户映射到对应角色。
func TestRBACMigrationSeedsRoles(t *testing.T) {
	st := newRBACStoreForTest(t)
	admin := roleByCode(t, st, "admin")
	viewer := roleByCode(t, st, "viewer")
	if admin.Builtin != 1 || viewer.Builtin != 1 {
		t.Fatalf("内置角色 builtin 标记错误: admin=%d viewer=%d", admin.Builtin, viewer.Builtin)
	}
	// SeedAdmin 创建的初始管理员应绑定 admin 角色
	if _, err := st.SeedAdmin("admin"); err != nil {
		t.Fatalf("种子管理员失败: %v", err)
	}
	var u model.User
	if err := st.Gorm().Where("user_name = 'admin'").First(&u).Error; err != nil {
		t.Fatalf("初始管理员不存在: %v", err)
	}
	if u.RoleID != admin.ID {
		t.Fatalf("初始管理员应绑定 admin 角色，实际 role_id=%d", u.RoleID)
	}
	_ = viewer
}

// TestSeedBuiltinMenusIdempotent 种子重复导入不产生重复行。
func TestSeedBuiltinMenusIdempotent(t *testing.T) {
	st := newRBACStoreForTest(t)
	first := countMenus(t, st)
	if first == 0 {
		t.Fatalf("内置菜单不应为空")
	}
	for i := 0; i < 2; i++ {
		if err := st.SeedBuiltinMenus(); err != nil {
			t.Fatalf("第 %d 次导入失败: %v", i+2, err)
		}
	}
	if got := countMenus(t, st); got != first {
		t.Fatalf("重复导入后菜单数应不变：首次 %d，现在 %d", first, got)
	}
	// 内置页面菜单应带国际化 key（恢复中英文菜单切换）
	var dash model.Menu
	if err := st.Gorm().Where("path = '/waf/dashboard'").First(&dash).Error; err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if dash.TitleKey != "menus.waf.dashboard" {
		t.Fatalf("内置菜单应携带 i18n key，实际 %q", dash.TitleKey)
	}
	// 目录/菜单/按钮三类都应存在
	var catalogs, menus, buttons int64
	st.Gorm().Model(&model.Menu{}).Where("menu_type = ?", "catalog").Count(&catalogs)
	st.Gorm().Model(&model.Menu{}).Where("menu_type = ?", "menu").Count(&menus)
	st.Gorm().Model(&model.Menu{}).Where("menu_type = ?", "button").Count(&buttons)
	if catalogs == 0 || menus == 0 || buttons == 0 {
		t.Fatalf("三类节点都应存在：catalog=%d menu=%d button=%d", catalogs, menus, buttons)
	}
}

// TestSeedBuiltinMenusPreservesUserToggles 内置菜单内容刷新但保留用户的显隐修改。
func TestSeedBuiltinMenusPreservesUserToggles(t *testing.T) {
	st := newRBACStoreForTest(t)
	if err := st.Gorm().Model(&model.Menu{}).Where("path = '/waf/ips'").
		Updates(map[string]any{"visible": 0, "name": "IP名单"}).Error; err != nil {
		t.Fatalf("预置修改失败: %v", err)
	}
	if err := st.SeedBuiltinMenus(); err != nil {
		t.Fatalf("再次导入失败: %v", err)
	}
	var m model.Menu
	if err := st.Gorm().Where("path = '/waf/ips'").First(&m).Error; err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if m.Visible != 0 {
		t.Fatalf("用户隐藏的菜单不应被种子重新置为可见")
	}
	if m.Name != "IP黑白名单" {
		t.Fatalf("内置菜单名称应被种子刷新为最新值，实际 %s", m.Name)
	}
}

// TestEffectivePerms 权限解析：角色菜单权限 ∪ 直授权限；admin 全集。
func TestEffectivePerms(t *testing.T) {
	st := newRBACStoreForTest(t)
	viewer := roleByCode(t, st, "viewer")
	admin := roleByCode(t, st, "admin")

	// admin 角色 → AllButtons 全集
	uAdmin := &model.User{RoleID: admin.ID}
	perms := st.EffectivePerms(uAdmin)
	for _, p := range store.AllButtons {
		if !perms[p] {
			t.Fatalf("admin 角色应持有 %s", p)
		}
	}

	// viewer 角色：默认授权全部目录/菜单（无按钮），应不含任何写权限码
	uViewer := &model.User{RoleID: viewer.ID}
	perms = st.EffectivePerms(uViewer)
	if perms["rule:write"] || perms["site:write"] || perms["menu:write"] {
		t.Fatalf("viewer 角色不应持有写权限")
	}
	if perms["audit:read"] {
		// viewer 默认授权不含审计菜单（保持旧 viewer 无 audit:read 的语义）
		t.Fatalf("viewer 默认授权不应包含 audit:read")
	}

	// 直授权限始终并入
	uDirect := &model.User{RoleID: viewer.ID, Buttons: `["rule:write"]`}
	perms = st.EffectivePerms(uDirect)
	if !perms["rule:write"] {
		t.Fatalf("直授权限 rule:write 应生效")
	}

	// 给 viewer 角色授权一个按钮菜单后，权限随之生效
	var btn model.Menu
	if err := st.Gorm().Where("perm_code = 'ip:ban' AND menu_type = 'button'").First(&btn).Error; err != nil {
		t.Fatalf("按钮节点不存在: %v", err)
	}
	if err := st.SetRoleMenus(viewer.ID, []uint{btn.ID}); err != nil {
		t.Fatalf("授权失败: %v", err)
	}
	perms = st.EffectivePerms(uViewer)
	if !perms["ip:ban"] {
		t.Fatalf("角色授权按钮后应持有 ip:ban")
	}
	// 授权为空后权限清空（直授权限仍在）
	if err := st.SetRoleMenus(viewer.ID, nil); err != nil {
		t.Fatalf("清空授权失败: %v", err)
	}
	perms = st.EffectivePerms(uViewer)
	if perms["ip:ban"] {
		t.Fatalf("清空授权后不应再持有 ip:ban")
	}
}

// TestRoleMenusForUser 未绑定角色的用户没有任何菜单；admin 全量可见。
func TestRoleMenusForUser(t *testing.T) {
	st := newRBACStoreForTest(t)
	admin := roleByCode(t, st, "admin")

	empty, err := st.RoleMenusForUser(&model.User{RoleID: 0})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("未绑定角色应无可见菜单，实际 %d 条", len(empty))
	}

	all, err := st.RoleMenusForUser(&model.User{RoleID: admin.ID})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	sawButton := false
	for _, m := range all {
		if m.MenuType == model.MenuTypeButton {
			sawButton = true
		}
	}
	if sawButton {
		t.Fatalf("路由菜单集合不应包含按钮节点")
	}
}

// TestSeedViewerRoleMenusNotOverride viewer 的既有授权不被种子覆盖。
func TestSeedViewerRoleMenusNotOverride(t *testing.T) {
	st := newRBACStoreForTest(t)
	viewer := roleByCode(t, st, "viewer")
	// 清空默认授权，只留一个菜单
	var m model.Menu
	if err := st.Gorm().Where("path = '/waf/dashboard'").First(&m).Error; err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if err := st.SetRoleMenus(viewer.ID, []uint{m.ID}); err != nil {
		t.Fatalf("设置授权失败: %v", err)
	}
	if err := st.SeedBuiltinMenus(); err != nil {
		t.Fatalf("再次导入失败: %v", err)
	}
	ids, err := st.RoleMenuIDs(viewer.ID)
	if err != nil {
		t.Fatalf("查询授权失败: %v", err)
	}
	if len(ids) != 1 || ids[0] != m.ID {
		t.Fatalf("viewer 既有授权不应被种子覆盖，实际 %v", ids)
	}
}

// TestBuiltinMenuPermCodes 种子覆盖的权限码应包含 RBAC 新增的两个写权限。
func TestBuiltinMenuPermCodes(t *testing.T) {
	codes := store.BuiltinMenuPermCodes()
	set := make(map[string]bool, len(codes))
	for _, c := range codes {
		set[c] = true
	}
	for _, want := range []string{"menu:write", "role:write", "ip:ban"} {
		if !set[want] {
			t.Fatalf("内置菜单权限码缺少 %s", want)
		}
	}
	// AllButtons 应是种子权限码的超集
	all := map[string]bool{}
	for _, b := range store.AllButtons {
		all[b] = true
	}
	for _, c := range codes {
		if !all[c] {
			t.Fatalf("AllButtons 缺少种子权限码 %s", c)
		}
	}
}

// TestRoleMenusAncestorCompletion 只授权子页面时父目录自动补齐（仅容器，不带权限）。
func TestRoleMenusAncestorCompletion(t *testing.T) {
	st := newRBACStoreForTest(t)
	viewer := roleByCode(t, st, "viewer")

	var bans, access model.Menu
	if err := st.Gorm().Where("path = '/waf/bans'").First(&bans).Error; err != nil {
		t.Fatalf("查询封禁菜单失败: %v", err)
	}
	if err := st.Gorm().Where("path = '/waf/access'").First(&access).Error; err != nil {
		t.Fatalf("查询访问控制目录失败: %v", err)
	}
	// 只授权封禁管理页
	if err := st.SetRoleMenus(viewer.ID, []uint{bans.ID}); err != nil {
		t.Fatalf("授权失败: %v", err)
	}
	menus, err := st.RoleMenusForUser(&model.User{RoleID: viewer.ID})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	paths := map[string]bool{}
	for _, m := range menus {
		paths[m.Path] = true
	}
	if !paths["/waf/access"] || !paths["/waf/bans"] {
		t.Fatalf("应同时可见父目录与页面，实际 %v", paths)
	}
	// 祖先补齐不放大权限：目录无权限码，授权集合仍只有封禁页的按钮权限
	perms := st.EffectivePerms(&model.User{RoleID: viewer.ID})
	if len(perms) != 0 {
		t.Fatalf("祖先补齐不应引入权限码，实际 %v", perms)
	}
}

// buttonsJSON 序列化按钮列表为 JSON 字符串。
func buttonsJSON(t *testing.T, list []string) string {
	t.Helper()
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	return string(b)
}
