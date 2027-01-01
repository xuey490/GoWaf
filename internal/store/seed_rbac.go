package store

import (
	"log"

	"gowaf/internal/store/model"
)

// 内置菜单/按钮种子：与控制台前端页面一一对应，启动时幂等导入 sys_menus。
//
// 规则（对齐 ImportBuiltinRules 的语义）：
//   1. 按 Key 匹配（非按钮 = path，按钮 = 父path + "/" + perm_code）：
//      库中不存在 → 创建（builtin=1）；已存在且 builtin=1 → 刷新内容字段
//      （名称/路由/组件/权限码/图标/排序），保留用户改过的 visible/status；
//   2. 命中的非内置（自建）菜单不 touching——管理员自建的同路径菜单优先；
//   3. viewer 内置角色在没有任何授权时，自动获得全部内置目录/菜单
//      （审计日志除外，保持旧 viewer 无 audit:read 权限的语义）。
//
// 目录（catalog）不存 component：路由接口按层级注入 /index/index 布局壳。

// builtinMenuDef 内置菜单元数据定义。
type builtinMenuDef struct {
	Key       string // 匹配键：非按钮 = path；按钮 = 父path + "/" + perm_code
	Parent    string // 父 Key，"" 表示根节点
	Name      string // 显示名（中文，管理界面直接可读）
	TitleKey  string // 国际化 key（前端语言包 menus.* 键，空 = 显示 Name 原文）
	Type      string // catalog/menu/button/link
	Path      string // 路由路径（按钮为空）
	Component string // 模板视图（前端 views 下的组件路径，按钮/目录为空）
	PermCode  string // 权限码（按钮必填；菜单可选作页面门禁）
	Icon      string // 菜单图标（iconify ri: 系列）
	Sort      int    // 排序，数字小的靠前
}

// builtinMenuDefs 全部内置菜单定义，父节点必须先于子节点出现。
// TitleKey 对齐前端语言包（src/locales/langs/{zh,en}.json）的 menus.* 键，
// 路由接口 meta.title 优先下发该键，前端按当前语言翻译。
var builtinMenuDefs = []builtinMenuDef{
	// ===== 安全态势 =====
	{Key: "/waf/overview", Name: "安全态势", TitleKey: "menus.waf.categories.overview", Type: model.MenuTypeCatalog, Path: "/waf/overview", Icon: "ri:dashboard-2-line", Sort: 10},
	{Key: "/waf/dashboard", Parent: "/waf/overview", Name: "安全总览", TitleKey: "menus.waf.dashboard", Type: model.MenuTypeMenu, Path: "/waf/dashboard", Component: "/waf/dashboard", Icon: "ri:dashboard-3-line", Sort: 10},
	{Key: "/waf/events", Parent: "/waf/overview", Name: "攻击事件", TitleKey: "menus.waf.events", Type: model.MenuTypeMenu, Path: "/waf/events", Component: "/waf/events", Icon: "ri:file-list-3-line", Sort: 20},
	{Key: "/waf/events/ip:ban", Parent: "/waf/events", Name: "事件封禁", Type: model.MenuTypeButton, PermCode: "ip:ban", Sort: 10},
	{Key: "/waf/intel", Parent: "/waf/overview", Name: "威胁情报", TitleKey: "menus.waf.intel", Type: model.MenuTypeMenu, Path: "/waf/intel", Component: "/waf/intel", Icon: "ri:radar-line", Sort: 30},
	{Key: "/waf/intel/ip:ban", Parent: "/waf/intel", Name: "情报源管理", Type: model.MenuTypeButton, PermCode: "ip:ban", Sort: 10},

	// ===== 规则防护 =====
	{Key: "/waf/protection", Name: "规则防护", TitleKey: "menus.waf.categories.protection", Type: model.MenuTypeCatalog, Path: "/waf/protection", Icon: "ri:shield-check-line", Sort: 20},
	{Key: "/waf/rules", Parent: "/waf/protection", Name: "检测规则", TitleKey: "menus.waf.rules", Type: model.MenuTypeMenu, Path: "/waf/rules", Component: "/waf/rules", Icon: "ri:filter-3-line", Sort: 10},
	{Key: "/waf/rules/rule:write", Parent: "/waf/rules", Name: "规则维护", Type: model.MenuTypeButton, PermCode: "rule:write", Sort: 10},
	{Key: "/waf/rules/rule:delete", Parent: "/waf/rules", Name: "规则删除", Type: model.MenuTypeButton, PermCode: "rule:delete", Sort: 20},
	{Key: "/waf/exceptions", Parent: "/waf/protection", Name: "规则例外", TitleKey: "menus.waf.exceptions", Type: model.MenuTypeMenu, Path: "/waf/exceptions", Component: "/waf/exceptions", Icon: "ri:filter-off-line", Sort: 20},
	{Key: "/waf/exceptions/rule:write", Parent: "/waf/exceptions", Name: "例外维护", Type: model.MenuTypeButton, PermCode: "rule:write", Sort: 10},
	{Key: "/waf/rulepacks", Parent: "/waf/protection", Name: "规则包订阅", TitleKey: "menus.waf.rulepacks", Type: model.MenuTypeMenu, Path: "/waf/rulepacks", Component: "/waf/rulepacks", Icon: "ri:archive-line", Sort: 30},
	{Key: "/waf/rulepacks/rule:write", Parent: "/waf/rulepacks", Name: "订阅管理", Type: model.MenuTypeButton, PermCode: "rule:write", Sort: 10},

	// ===== 访问控制 =====
	{Key: "/waf/access", Name: "访问控制", TitleKey: "menus.waf.categories.access", Type: model.MenuTypeCatalog, Path: "/waf/access", Icon: "ri:lock-2-line", Sort: 30},
	{Key: "/waf/policies", Parent: "/waf/access", Name: "精准访问控制", TitleKey: "menus.waf.policies", Type: model.MenuTypeMenu, Path: "/waf/policies", Component: "/waf/policies", Icon: "ri:shield-keyhole-line", Sort: 10},
	{Key: "/waf/policies/policy:write", Parent: "/waf/policies", Name: "策略维护", Type: model.MenuTypeButton, PermCode: "policy:write", Sort: 10},
	{Key: "/waf/ips", Parent: "/waf/access", Name: "IP黑白名单", TitleKey: "menus.waf.ips", Type: model.MenuTypeMenu, Path: "/waf/ips", Component: "/waf/ips", Icon: "ri:user-forbid-line", Sort: 20},
	{Key: "/waf/ips/ip:ban", Parent: "/waf/ips", Name: "名单管理", Type: model.MenuTypeButton, PermCode: "ip:ban", Sort: 10},
	{Key: "/waf/bans", Parent: "/waf/access", Name: "封禁管理", TitleKey: "menus.waf.bans", Type: model.MenuTypeMenu, Path: "/waf/bans", Component: "/waf/bans", Icon: "ri:forbid-2-line", Sort: 30},
	{Key: "/waf/bans/ip:ban", Parent: "/waf/bans", Name: "封禁操作", Type: model.MenuTypeButton, PermCode: "ip:ban", Sort: 10},
	{Key: "/waf/bots", Parent: "/waf/access", Name: "Bot管理", TitleKey: "menus.waf.bots", Type: model.MenuTypeMenu, Path: "/waf/bots", Component: "/waf/bots", Icon: "ri:robot-2-line", Sort: 40},
	{Key: "/waf/bots/bot:write", Parent: "/waf/bots", Name: "策略维护", Type: model.MenuTypeButton, PermCode: "bot:write", Sort: 10},
	{Key: "/waf/ja4", Parent: "/waf/access", Name: "JA4指纹", TitleKey: "menus.waf.ja4", Type: model.MenuTypeMenu, Path: "/waf/ja4", Component: "/waf/ja4", Icon: "ri:fingerprint-line", Sort: 50},
	{Key: "/waf/ja4/policy:write", Parent: "/waf/ja4", Name: "指纹规则", Type: model.MenuTypeButton, PermCode: "policy:write", Sort: 10},

	// ===== 站点接入 =====
	{Key: "/waf/site-access", Name: "站点接入", TitleKey: "menus.waf.categories.siteAccess", Type: model.MenuTypeCatalog, Path: "/waf/site-access", Icon: "ri:global-line", Sort: 40},
	{Key: "/waf/sites", Parent: "/waf/site-access", Name: "站点管理", TitleKey: "menus.waf.sites", Type: model.MenuTypeMenu, Path: "/waf/sites", Component: "/waf/sites", Icon: "ri:server-line", Sort: 10},
	{Key: "/waf/sites/site:write", Parent: "/waf/sites", Name: "站点维护", Type: model.MenuTypeButton, PermCode: "site:write", Sort: 10},
	{Key: "/waf/certs", Parent: "/waf/site-access", Name: "证书管理", TitleKey: "menus.waf.certs", Type: model.MenuTypeMenu, Path: "/waf/certs", Component: "/waf/certs", Icon: "ri:key-2-line", Sort: 20},
	{Key: "/waf/certs/settings:write", Parent: "/waf/certs", Name: "证书维护", Type: model.MenuTypeButton, PermCode: "settings:write", Sort: 10},
	{Key: "/waf/nodes", Parent: "/waf/site-access", Name: "节点管理", TitleKey: "menus.waf.nodes", Type: model.MenuTypeMenu, Path: "/waf/nodes", Component: "/waf/nodes", Icon: "ri:route-line", Sort: 30},
	{Key: "/waf/nodes/node:write", Parent: "/waf/nodes", Name: "节点维护", Type: model.MenuTypeButton, PermCode: "node:write", Sort: 10},
	{Key: "/waf/cache", Parent: "/waf/site-access", Name: "页面缓存", TitleKey: "menus.waf.cache", Type: model.MenuTypeMenu, Path: "/waf/cache", Component: "/waf/cache", Icon: "ri:hard-drive-3-line", Sort: 40},
	{Key: "/waf/cache/cache:write", Parent: "/waf/cache", Name: "缓存维护", Type: model.MenuTypeButton, PermCode: "cache:write", Sort: 10},

	// ===== AI 助手 =====
	{Key: "/waf/ai", Name: "AI助手", TitleKey: "menus.waf.categories.ai", Type: model.MenuTypeCatalog, Path: "/waf/ai", Icon: "ri:brain-line", Sort: 50},
	{Key: "/waf/ai-providers", Parent: "/waf/ai", Name: "模型接入", TitleKey: "menus.waf.aiProviders", Type: model.MenuTypeMenu, Path: "/waf/ai-providers", Component: "/waf/ai-providers", Icon: "ri:cpu-line", Sort: 10},
	{Key: "/waf/ai-providers/ai:manage", Parent: "/waf/ai-providers", Name: "服务商管理", Type: model.MenuTypeButton, PermCode: "ai:manage", Sort: 10},
	{Key: "/waf/ai-assistant", Parent: "/waf/ai", Name: "AI对话", TitleKey: "menus.waf.aiAssistant", Type: model.MenuTypeMenu, Path: "/waf/ai-assistant", Component: "/waf/ai-assistant", Icon: "ri:robot-2-line", Sort: 20},
	{Key: "/waf/ai-assistant/ai:operate", Parent: "/waf/ai-assistant", Name: "对话操作", Type: model.MenuTypeButton, PermCode: "ai:operate", Sort: 10},
	{Key: "/waf/ai-proposals", Parent: "/waf/ai", Name: "智能建议", TitleKey: "menus.waf.aiProposals", Type: model.MenuTypeMenu, Path: "/waf/ai-proposals", Component: "/waf/ai-proposals", Icon: "ri:magic-line", Sort: 30},
	{Key: "/waf/ai-proposals/ai:operate", Parent: "/waf/ai-proposals", Name: "建议操作", Type: model.MenuTypeButton, PermCode: "ai:operate", Sort: 10},
	{Key: "/waf/ai-proposals/rule:write", Parent: "/waf/ai-proposals", Name: "建议审批", Type: model.MenuTypeButton, PermCode: "rule:write", Sort: 20},
	{Key: "/waf/ai-proposals/ip:ban", Parent: "/waf/ai-proposals", Name: "应用封禁", Type: model.MenuTypeButton, PermCode: "ip:ban", Sort: 30},

	// ===== 运行维护 =====
	{Key: "/waf/operations", Name: "运行维护", TitleKey: "menus.waf.categories.operations", Type: model.MenuTypeCatalog, Path: "/waf/operations", Icon: "ri:apps-2-line", Sort: 60},
	{Key: "/waf/plugins", Parent: "/waf/operations", Name: "运行时插件", TitleKey: "menus.waf.plugins", Type: model.MenuTypeMenu, Path: "/waf/plugins", Component: "/waf/plugins", Icon: "ri:puzzle-line", Sort: 10},
	{Key: "/waf/plugins/settings:write", Parent: "/waf/plugins", Name: "插件管理", Type: model.MenuTypeButton, PermCode: "settings:write", Sort: 10},
	{Key: "/waf/notify", Parent: "/waf/operations", Name: "告警通知", TitleKey: "menus.waf.notify", Type: model.MenuTypeMenu, Path: "/waf/notify", Component: "/waf/notify", Icon: "ri:notification-3-line", Sort: 20},
	{Key: "/waf/notify/settings:write", Parent: "/waf/notify", Name: "通知管理", Type: model.MenuTypeButton, PermCode: "settings:write", Sort: 10},
	{Key: "/waf/tasks", Parent: "/waf/operations", Name: "计划任务", TitleKey: "menus.waf.tasks", Type: model.MenuTypeMenu, Path: "/waf/tasks", Component: "/waf/tasks", Icon: "ri:timer-2-line", Sort: 30},
	{Key: "/waf/tasks/settings:write", Parent: "/waf/tasks", Name: "任务管理", Type: model.MenuTypeButton, PermCode: "settings:write", Sort: 10},

	// ===== 系统管理 =====
	{Key: "/waf/system", Name: "系统管理", TitleKey: "menus.waf.categories.system", Type: model.MenuTypeCatalog, Path: "/waf/system", Icon: "ri:settings-3-line", Sort: 70},
	{Key: "/waf/settings", Parent: "/waf/system", Name: "系统设置", TitleKey: "menus.waf.settings", Type: model.MenuTypeMenu, Path: "/waf/settings", Component: "/waf/settings", Icon: "ri:settings-4-line", Sort: 10},
	{Key: "/waf/settings/settings:write", Parent: "/waf/settings", Name: "参数设置", Type: model.MenuTypeButton, PermCode: "settings:write", Sort: 10},
	{Key: "/waf/users", Parent: "/waf/system", Name: "用户管理", TitleKey: "menus.waf.users", Type: model.MenuTypeMenu, Path: "/waf/users", Component: "/waf/users", Icon: "ri:team-line", Sort: 20},
	{Key: "/waf/users/user:write", Parent: "/waf/users", Name: "账号维护", Type: model.MenuTypeButton, PermCode: "user:write", Sort: 10},
	{Key: "/waf/account", Parent: "/waf/system", Name: "个人中心", TitleKey: "menus.waf.account", Type: model.MenuTypeMenu, Path: "/waf/account", Component: "/waf/account", Icon: "ri:shield-user-line", Sort: 30},
	{Key: "/waf/audit", Parent: "/waf/system", Name: "审计日志", TitleKey: "menus.waf.audit", Type: model.MenuTypeMenu, Path: "/waf/audit", Component: "/waf/audit", Icon: "ri:history-line", PermCode: "audit:read", Sort: 40},

	// ===== 权限管理（RBAC） =====
	{Key: "/system", Name: "权限管理", TitleKey: "menus.system.title", Type: model.MenuTypeCatalog, Path: "/system", Icon: "ri:user-3-line", Sort: 80},
	{Key: "/system/menu", Parent: "/system", Name: "菜单管理", TitleKey: "menus.system.menu", Type: model.MenuTypeMenu, Path: "/system/menu", Component: "/system/menu", Icon: "ri:menu-line", Sort: 10},
	{Key: "/system/menu/menu:write", Parent: "/system/menu", Name: "菜单维护", Type: model.MenuTypeButton, PermCode: "menu:write", Sort: 10},
	{Key: "/system/role", Parent: "/system", Name: "角色管理", TitleKey: "menus.system.role", Type: model.MenuTypeMenu, Path: "/system/role", Component: "/system/role", Icon: "ri:user-settings-line", Sort: 20},
	{Key: "/system/role/role:write", Parent: "/system/role", Name: "角色维护", Type: model.MenuTypeButton, PermCode: "role:write", Sort: 10},
}

// builtinMenuKey 计算菜单记录在种子体系里的匹配键。
// 参数 m：菜单记录；pathByID：ID → 路径映射（用于按钮拼接父路径）。
// 返回 string：非按钮返回 path；按钮返回 "父path/perm_code"；根按钮返回 "/perm_code"。
func builtinMenuKey(m model.Menu, pathByID map[uint]string) string {
	if m.MenuType != model.MenuTypeButton {
		return m.Path
	}
	parent := pathByID[m.ParentID]
	if parent == "" {
		parent = "/"
	}
	return parent + "/" + m.PermCode
}

// SeedBuiltinMenus 幂等导入内置菜单与按钮，并兜底初始化 viewer 角色的默认授权。
// 返回 error：查询或写库失败时返回错误；单条失败立即中止。
func (s *Store) SeedBuiltinMenus() error {
	if err := s.seedBuiltinMenuRows(); err != nil {
		return err
	}
	return s.seedViewerRoleMenus()
}

// seedBuiltinMenuRows 按定义顺序做「缺失即建、内置即刷」的幂等导入。
func (s *Store) seedBuiltinMenuRows() error {
	var list []model.Menu
	if err := s.gorm.Order("id ASC").Find(&list).Error; err != nil {
		return err
	}
	pathByID := make(map[uint]string, len(list))
	for _, m := range list {
		pathByID[m.ID] = m.Path
	}
	byKey := make(map[string]model.Menu, len(list))
	for _, m := range list {
		k := builtinMenuKey(m, pathByID)
		if _, exists := byKey[k]; !exists {
			byKey[k] = m
		}
	}

	now := NowMS()
	keyToID := make(map[string]uint, len(builtinMenuDefs))
	// 先把已存在菜单的 Key→ID 记进映射，供新按钮挂靠父节点
	for _, def := range builtinMenuDefs {
		if old, ok := byKey[def.Key]; ok {
			keyToID[def.Key] = old.ID
		}
	}
	for _, def := range builtinMenuDefs {
		parentID := uint(0)
		if def.Parent != "" {
			id, ok := keyToID[def.Parent]
			if !ok {
				// 父节点既不在种子映射也不在库里（如被管理员删除父目录）：
				// 记日志跳过子节点，避免挂到错误层级
				log.Printf("[store] 跳过内置菜单 %s：父节点 %s 不存在", def.Key, def.Parent)
				continue
			}
			parentID = id
		}
		if old, ok := byKey[def.Key]; ok {
			keyToID[def.Key] = old.ID
			// 自建菜单不 touching；内置菜单刷新内容字段，保留 visible/status
			if old.Builtin != 1 {
				continue
			}
			if old.Name == def.Name && old.TitleKey == def.TitleKey && old.ParentID == parentID &&
				old.Component == def.Component && old.PermCode == def.PermCode &&
				old.Icon == def.Icon && old.SortOrder == def.Sort {
				continue
			}
			updates := map[string]any{
				"name":       def.Name,
				"title_key":  def.TitleKey,
				"parent_id":  parentID,
				"component":  def.Component,
				"perm_code":  def.PermCode,
				"icon":       def.Icon,
				"sort_order": def.Sort,
				"updated_at": now,
			}
			if err := s.gorm.Model(&model.Menu{}).Where("id = ?", old.ID).Updates(updates).Error; err != nil {
				return err
			}
			pathByID[old.ID] = def.Path
			continue
		}
		row := model.Menu{
			ParentID:  parentID,
			Name:      def.Name,
			TitleKey:  def.TitleKey,
			MenuType:  def.Type,
			Path:      def.Path,
			Component: def.Component,
			PermCode:  def.PermCode,
			Icon:      def.Icon,
			SortOrder: def.Sort,
			Visible:   1,
			Status:    1,
			Builtin:   1,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := s.gorm.Create(&row).Error; err != nil {
			return err
		}
		keyToID[def.Key] = row.ID
		pathByID[row.ID] = row.Path
		byKey[def.Key] = row
	}
	return nil
}

// seedViewerRoleMenus viewer 内置角色在「零授权」状态下自动获得全部内置
// 目录/菜单（audit:read 门槛页除外）。已有授权则完全不碰。
func (s *Store) seedViewerRoleMenus() error {
	var viewer model.Role
	if err := s.gorm.Where("code = 'viewer'").First(&viewer).Error; err != nil {
		return nil // 角色不存在（被删）时不兜底，静默返回
	}
	var n int64
	if err := s.gorm.Model(&model.RoleMenu{}).Where("role_id = ?", viewer.ID).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var menus []model.Menu
	if err := s.gorm.Where("builtin = 1 AND status = 1 AND menu_type <> ? AND (perm_code = '' OR perm_code <> 'audit:read')",
		model.MenuTypeButton).Find(&menus).Error; err != nil {
		return err
	}
	for _, m := range menus {
		if err := s.gorm.Create(&model.RoleMenu{RoleID: viewer.ID, MenuID: m.ID}).Error; err != nil {
			return err
		}
	}
	return nil
}

// BuiltinMenuPermCodes 返回内置菜单种子中出现的全部权限码（去重、保序），
// 供 AllButtons 等权限全集校验使用。
func BuiltinMenuPermCodes() []string {
	seen := make(map[string]bool)
	out := make([]string, 0, 16)
	for _, def := range builtinMenuDefs {
		if def.PermCode == "" || seen[def.PermCode] {
			continue
		}
		seen[def.PermCode] = true
		out = append(out, def.PermCode)
	}
	return out
}
