package handler

import (
	"fmt"
	"sort"

	"github.com/gin-gonic/gin"

	"gowaf/internal/admin/middleware"
	"gowaf/internal/admin/response"
	"gowaf/internal/store/model"
)

// 动态路由接口：GET /api/v3/system/menus
//
// 返回当前用户（按绑定角色授权）可见的菜单树，形状对齐前端 AppRouteRecord：
//   {path, name, component, meta:{title, icon, keepAlive, link, authList}, children}
//
// 契约要点（与 Frontend/src/router/core/* 对齐，不可随意改动）：
//   1. 一级目录 component 固定 /index/index（RouteValidator 强制）；
//   2. 叶子页面必须有 component，否则路由注册直接抛错；
//   3. 外链用 meta.link 表达，前端点击时新窗口打开，不参与路由注册校验；
//   4. 按钮节点不进树，聚合为各页面节点的 meta.authList（v-auth/hasAuth 数据源）；
//   5. name 必须唯一（RouteRegistry 按 name 注册），用 Route_<菜单ID> 合成。

// routeAuthItem 前端 meta.authList 元素：按钮标题 + 权限标识。
type routeAuthItem struct {
	Title    string `json:"title"`
	AuthMark string `json:"authMark"`
}

// routeMeta 前端 RouteMeta 的后端子集。
type routeMeta struct {
	Title     string          `json:"title"`               // 菜单标题（DB 中的中文名，前端原样显示）
	Icon      string          `json:"icon,omitempty"`      // iconify 图标
	IsHide    bool            `json:"isHide,omitempty"`    // 隐藏菜单（visible=0）
	KeepAlive bool            `json:"keepAlive,omitempty"` // 页面缓存
	Link      string          `json:"link,omitempty"`      // 外链地址（外链节点专用）
	AuthList  []routeAuthItem `json:"authList,omitempty"`  // 该节点子树聚合的按钮权限
}

// routeNode 动态路由树节点。
type routeNode struct {
	Path      string      `json:"path"`
	Name      string      `json:"name"`
	Component string      `json:"component,omitempty"`
	Meta      routeMeta   `json:"meta"`
	Children  []routeNode `json:"children,omitempty"`
}

// UserRoutes 返回当前登录用户可见的动态路由树（RBAC 过滤后）。
// 路由：GET /api/v3/system/menus（需登录；前端 backend 模式登录后自动调用）。
// 参数 c：Gin 上下文，用户 ID 取自鉴权中间件。
// 返回：200 返回 AppRouteRecord 数组；用户不存在返回 401。
func (s *Server) UserRoutes(c *gin.Context) {
	uid := c.GetUint(middleware.CtxUserID)
	var u model.User
	if err := s.Store.Gorm().First(&u, uid).Error; err != nil {
		response.Unauthorized(c, "账号不存在")
		return
	}

	menus, err := s.Store.RoleMenusForUser(&u)
	if err != nil {
		s.failDB(c, err)
		return
	}

	// 按钮授权集合：按钮节点必须被角色单独授权才进 authList
	//（页面授权 ≠ 按钮授权）；admin 角色持有全部启用的按钮。
	authorized := make(map[uint]bool, 64)
	isAdmin := u.Role == "admin"
	if !isAdmin && u.RoleID > 0 {
		var n int64
		if err := s.Store.Gorm().Model(&model.Role{}).
			Where("id = ? AND code = 'admin' AND status = 1", u.RoleID).Count(&n).Error; err == nil && n > 0 {
			isAdmin = true
		}
	}
	if isAdmin {
		var ids []uint
		if err := s.Store.Gorm().Model(&model.Menu{}).Where("status = 1").Pluck("id", &ids).Error; err == nil {
			for _, id := range ids {
				authorized[id] = true
			}
		}
	} else if u.RoleID > 0 {
		if ids, err := s.Store.RoleMenuIDs(u.RoleID); err == nil {
			for _, id := range ids {
				authorized[id] = true
			}
		}
	}

	// 按钮按父节点归组，供 buildRouteNodes 聚合成 meta.authList
	buttonParent := make(map[uint][]model.Menu)
	var buttons []model.Menu
	if err := s.Store.Gorm().Where("status = 1 AND menu_type = ?", model.MenuTypeButton).
		Order("sort_order ASC, id ASC").Find(&buttons).Error; err == nil {
		for _, b := range buttons {
			if authorized[b.ID] {
				buttonParent[b.ParentID] = append(buttonParent[b.ParentID], b)
			}
		}
	}

	nodes := buildRouteNodes(menus, buttonParent, 0)
	if nodes == nil {
		nodes = []routeNode{}
	}
	response.OK(c, nodes)
}

// buildRouteNodes 把授权菜单列表装配成路由树：递归组装、聚合按钮权限、
// 剪掉空目录与缺组件的页面，保证输出满足前端路由校验。
// 参数 list：授权菜单（按 sort_order 升序）；buttonParent：父菜单 ID → 按钮列表；
// depth：当前层级（0 = 根）。
// 返回 []routeNode：子树节点；目录无有效子节点时整体剪除。
func buildRouteNodes(list []model.Menu, buttonParent map[uint][]model.Menu, depth int) []routeNode {
	// 按父节点分组（list 已按 sort_order 排序，分组后顺序保持）
	childrenOf := make(map[uint][]model.Menu, len(list))
	roots := make([]model.Menu, 0, len(list))
	for _, m := range list {
		if hasMenu(list, m.ParentID) {
			childrenOf[m.ParentID] = append(childrenOf[m.ParentID], m)
		} else {
			roots = append(roots, m)
		}
	}

	out := make([]routeNode, 0, len(roots))
	for _, m := range roots {
		node, ok := buildRouteNode(m, childrenOf, buttonParent, depth)
		if ok {
			out = append(out, node)
		}
	}
	return out
}

// menuTitle 返回菜单节点的展示标题：优先 i18n key（前端按语言翻译），
// 无 key 时回落中文名原文。
func menuTitle(m model.Menu) string {
	if m.TitleKey != "" {
		return m.TitleKey
	}
	return m.Name
}

// hasMenu 判断 list 中是否存在指定 ID 的菜单（父节点必须在授权集合内才成链）。
func hasMenu(list []model.Menu, id uint) bool {
	if id == 0 {
		return false
	}
	for _, m := range list {
		if m.ID == id {
			return true
		}
	}
	return false
}

// buildRouteNode 构造单个路由节点并递归子树；返回 ok=false 表示该节点应被剪除。
func buildRouteNode(m model.Menu, childrenOf map[uint][]model.Menu, buttonParent map[uint][]model.Menu, depth int) (routeNode, bool) {
	node := routeNode{
		Path: m.Path,
		Name: fmt.Sprintf("Route_%d", m.ID),
		Meta: routeMeta{
			// Title 优先下发国际化 key（内置菜单 menus.* 键），前端 formatMenuTitle
			// 按当前语言翻译；自建菜单无 key 时原样显示中文名
			Title:  menuTitle(m),
			Icon:   m.Icon,
			IsHide: m.Visible == 0,
		},
	}

	// 递归子节点
	kids := childrenOf[m.ID]
	for _, child := range kids {
		cn, ok := buildRouteNode(child, childrenOf, buttonParent, depth+1)
		if ok {
			node.Children = append(node.Children, cn)
		}
	}

	switch m.MenuType {
	case model.MenuTypeLink:
		// 外链：前端点击新窗口打开 meta.link；不参与路由跳转
		node.Meta.Link = m.Path
		node.Meta.KeepAlive = false
		return node, true
	case model.MenuTypeCatalog:
		// 目录必须有有效子节点，否则剪除；一级目录挂布局壳
		if len(node.Children) == 0 {
			return node, false
		}
		if depth == 0 {
			node.Component = "/index/index"
		}
		// 目录可点击落点由前端 resolveDefaultRedirect 自动推导
		node.Meta.KeepAlive = false
	case model.MenuTypeMenu:
		// 页面必须有组件，否则前端注册会抛错；脏数据直接剪除
		if m.Component == "" {
			return node, false
		}
		node.Component = m.Component
		node.Meta.KeepAlive = true
	default:
		return node, false
	}

	// 聚合子树按钮权限到 authList（供前端 v-auth/hasAuth 判断）
	auths := collectAuthItems(m, childrenOf, buttonParent)
	if len(auths) > 0 {
		node.Meta.AuthList = auths
	}
	return node, true
}

// collectAuthItems 收集节点子树内全部按钮的权限项（含自身直接按钮）。
func collectAuthItems(m model.Menu, childrenOf map[uint][]model.Menu, buttonParent map[uint][]model.Menu) []routeAuthItem {
	items := make([]routeAuthItem, 0, 4)
	for _, b := range buttonParent[m.ID] {
		items = append(items, routeAuthItem{Title: b.Name, AuthMark: b.PermCode})
	}
	for _, child := range childrenOf[m.ID] {
		items = append(items, collectAuthItems(child, childrenOf, buttonParent)...)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].AuthMark < items[j].AuthMark })
	return items
}
