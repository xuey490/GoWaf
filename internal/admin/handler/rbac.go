package handler

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gowaf/internal/admin/middleware"
	"gowaf/internal/admin/response"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// 菜单/角色管理（RBAC）接口。
//
// 权限模型：
//   - 读接口（菜单树、角色列表）登录即可：用户页绑定角色、路由生成都需要读；
//   - 写接口分别要求 menu:write / role:write 权限码（挂在「系统管理」按钮权限下）。

// menuNode 菜单树节点：model.Menu 全字段 + children 子树。
type menuNode struct {
	model.Menu
	Children []*menuNode `json:"children"`
}

// buildMenuTree 把扁平菜单列表装配成树（按 sort_order 升序、id 升序）。
// 参数 list：数据库读出的菜单记录（任意顺序）；withButtons：true 时保留按钮节点。
// 返回 []*menuNode：根节点列表；无子节点的目录/菜单 children 为空数组。
func buildMenuTree(list []model.Menu, withButtons bool) []*menuNode {
	nodes := make(map[uint]*menuNode, len(list))
	roots := make([]*menuNode, 0, 8)
	for i := range list {
		m := list[i]
		if !withButtons && m.MenuType == model.MenuTypeButton {
			continue
		}
		nodes[m.ID] = &menuNode{Menu: m, Children: []*menuNode{}}
	}
	for i := range list {
		m := list[i]
		if !withButtons && m.MenuType == model.MenuTypeButton {
			continue
		}
		n := nodes[m.ID]
		if parent, ok := nodes[m.ParentID]; ok && m.ParentID != m.ID {
			parent.Children = append(parent.Children, n)
		} else {
			roots = append(roots, n)
		}
	}
	return roots
}

// MenuTree 返回完整菜单树（含按钮节点），供菜单管理页面展示与编辑。
// 路由：GET /api/menus（需登录）。
// 参数 c：Gin 上下文，查询参数 keyword 可按名称/路径/权限码模糊过滤（命中节点连同其祖先返回）。
// 返回：200 返回树形数组；数据库失败返回 500。
func (s *Server) MenuTree(c *gin.Context) {
	var list []model.Menu
	if err := s.Store.Gorm().Order("sort_order ASC, id ASC").Find(&list).Error; err != nil {
		s.failDB(c, err)
		return
	}
	if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
		list = filterMenuKeyword(list, kw)
	}
	response.OK(c, buildMenuTree(list, true))
}

// filterMenuKeyword 按关键字过滤菜单：保留命中节点与其全部祖先，保持原顺序。
// 参数 list：全量菜单（按展示顺序）；kw：关键字（匹配名称/路径/组件/权限码，忽略大小写）。
// 返回 []model.Menu：过滤后的子集。
func filterMenuKeyword(list []model.Menu, kw string) []model.Menu {
	lk := strings.ToLower(kw)
	byID := make(map[uint]model.Menu, len(list))
	for _, m := range list {
		byID[m.ID] = m
	}
	keep := make(map[uint]bool, len(list))
	for _, m := range list {
		hit := strings.Contains(strings.ToLower(m.Name), lk) ||
			strings.Contains(strings.ToLower(m.Path), lk) ||
			strings.Contains(strings.ToLower(m.Component), lk) ||
			strings.Contains(strings.ToLower(m.PermCode), lk)
		if !hit {
			continue
		}
		// 命中节点连同祖先链一起保留，树形展示不断层
		for p := m; p.ID != 0; {
			keep[p.ID] = true
			parent, ok := byID[p.ParentID]
			if !ok {
				break
			}
			p = parent
		}
	}
	out := make([]model.Menu, 0, len(keep))
	for _, m := range list {
		if keep[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

// ===== 菜单写操作 =====

type menuRequest struct {
	ParentID  *uint   `json:"parentId"`
	Name      *string `json:"name"`
	TitleKey  *string `json:"titleKey"`
	MenuType  *string `json:"menuType"`
	Path      *string `json:"path"`
	Component *string `json:"component"`
	PermCode  *string `json:"permCode"`
	Icon      *string `json:"icon"`
	SortOrder *int    `json:"sortOrder"`
	Visible   *int    `json:"visible"`
	Status    *int    `json:"status"`
}

// validMenuTypes 菜单节点类型白名单。
var validMenuTypes = map[string]bool{
	model.MenuTypeCatalog: true,
	model.MenuTypeMenu:    true,
	model.MenuTypeButton:  true,
	model.MenuTypeLink:    true,
}

// validateMenu 校验菜单节点字段与类型约束。
// 参数 m：待校验的字段值；parent：父节点（parentID=0 时为 nil）。
// 返回 string：校验失败原因；"" 表示通过。
func validateMenu(m *model.Menu, parent *model.Menu) string {
	switch m.MenuType {
	case model.MenuTypeMenu:
		if !strings.HasPrefix(m.Path, "/") {
			return "菜单路由必须以 / 开头"
		}
		if strings.TrimSpace(m.Component) == "" {
			return "菜单必须配置模板视图"
		}
	case model.MenuTypeLink:
		if !strings.HasPrefix(m.Path, "http://") && !strings.HasPrefix(m.Path, "https://") {
			return "外链地址必须以 http(s):// 开头"
		}
		if m.Component != "" {
			return "外链不需要配置模板视图"
		}
	case model.MenuTypeButton:
		if strings.TrimSpace(m.PermCode) == "" {
			return "按钮必须配置权限码"
		}
		if m.Path != "" || m.Component != "" {
			return "按钮不配置路由与模板视图"
		}
		if parent == nil || parent.MenuType == model.MenuTypeButton {
			return "按钮必须挂在目录或菜单下"
		}
	case model.MenuTypeCatalog:
		if m.Path != "" && !strings.HasPrefix(m.Path, "/") {
			return "目录路由前缀必须以 / 开头"
		}
		if m.Component != "" {
			return "目录不需要配置模板视图"
		}
	default:
		return "菜单类型非法"
	}
	return ""
}

// MenuCreate 新增菜单节点（目录/菜单/按钮/外链），menu:write 权限。
// 路由：POST /api/menus。
// 参数 c：Gin 上下文，JSON 请求体为 menuRequest 全字段。
// 返回：201/200 返回新节点 ID；父节点不存在、类型约束不满足返回 400。
func (s *Server) MenuCreate(c *gin.Context) {
	var req menuRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体非法")
		return
	}
	m, errText := assembleMenu(&req)
	if errText != "" {
		response.BadRequest(c, errText)
		return
	}
	if m.ParentID > 0 {
		var parent model.Menu
		if err := s.Store.Gorm().First(&parent, m.ParentID).Error; err != nil {
			response.BadRequest(c, "父级菜单不存在")
			return
		}
		if errText := validateMenu(m, &parent); errText != "" {
			response.BadRequest(c, errText)
			return
		}
	} else if errText := validateMenu(m, nil); errText != "" {
		response.BadRequest(c, errText)
		return
	}
	if err := s.Store.Gorm().Create(m).Error; err != nil {
		s.failDB(c, err)
		return
	}
	s.Store.Audit(model.AuditLog{
		TS: store.NowMS(), Operator: currentOperator(c), ClientIP: middleware.ClientIP(c),
		Action: "menu.create", Object: "menu", ObjectID: strconv.FormatUint(uint64(m.ID), 10), After: m.Name,
	})
	response.OK(c, gin.H{"id": m.ID})
}

// MenuUpdate 修改菜单节点，menu:write 权限。内置菜单允许修改显示属性，但
// 类型/路由/组件/权限码不可改动（它们与二进制内置页面绑定）。
// 路由：PUT /api/menus/:id。
// 参数 c：Gin 上下文，URL 参数 id，JSON 请求体为 menuRequest 可选字段。
// 返回：200 返回 {"ok":true}；节点不存在或约束不满足返回 400/404。
func (s *Server) MenuUpdate(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.BadRequest(c, "菜单 ID 非法")
		return
	}
	var req menuRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体非法")
		return
	}
	var m model.Menu
	if err := s.Store.Gorm().First(&m, id).Error; err != nil {
		response.NotFound(c, "菜单不存在")
		return
	}

	updates := map[string]any{"updated_at": store.NowMS()}
	if req.Name != nil {
		updates["name"] = strings.TrimSpace(*req.Name)
	}
	if req.ParentID != nil && *req.ParentID != m.ParentID {
		if uint64(*req.ParentID) == id {
			response.BadRequest(c, "父级不能是自身")
			return
		}
		if *req.ParentID > 0 {
			var parent model.Menu
			if err := s.Store.Gorm().First(&parent, *req.ParentID).Error; err != nil {
				response.BadRequest(c, "父级菜单不存在")
				return
			}
			if parent.MenuType == model.MenuTypeButton {
				response.BadRequest(c, "父级不能是按钮")
				return
			}
			// 移动节点不得挂到自己的子孙下，否则形成环
			if isDescendant(s, m.ID, *req.ParentID) {
				response.BadRequest(c, "父级不能是自己的子节点")
				return
			}
		}
		updates["parent_id"] = *req.ParentID
	}
	// 结构性字段（类型/路由/组件/权限码）：内置菜单锁定，自建菜单可改
	structural := false
	if req.MenuType != nil && *req.MenuType != m.MenuType {
		if m.Builtin == 1 {
			response.BadRequest(c, "内置菜单不允许修改类型")
			return
		}
		structural = true
	}
	if req.Path != nil && *req.Path != m.Path {
		if m.Builtin == 1 {
			response.BadRequest(c, "内置菜单不允许修改路由")
			return
		}
		structural = true
	}
	if req.Component != nil && *req.Component != m.Component {
		if m.Builtin == 1 {
			response.BadRequest(c, "内置菜单不允许修改模板视图")
			return
		}
		structural = true
	}
	if req.PermCode != nil && *req.PermCode != m.PermCode {
		if m.Builtin == 1 {
			response.BadRequest(c, "内置菜单不允许修改权限码")
			return
		}
		structural = true
	}

	// 组装校验视图：以「改完后的字段值」整体校验类型约束
	view := m
	if v, ok := updates["name"].(string); ok {
		view.Name = v
	}
	if v, ok := updates["parent_id"].(uint); ok {
		view.ParentID = v
	}
	if structural {
		if req.MenuType != nil {
			view.MenuType = *req.MenuType
		}
		if req.Path != nil {
			view.Path = strings.TrimSpace(*req.Path)
		}
		if req.Component != nil {
			view.Component = strings.TrimSpace(*req.Component)
		}
		if req.PermCode != nil {
			view.PermCode = strings.TrimSpace(*req.PermCode)
		}
	}
	var parent *model.Menu
	if view.ParentID > 0 {
		var p model.Menu
		if err := s.Store.Gorm().First(&p, view.ParentID).Error; err != nil {
			response.BadRequest(c, "父级菜单不存在")
			return
		}
		parent = &p
	}
	if errText := validateMenu(&view, parent); errText != "" {
		response.BadRequest(c, errText)
		return
	}
	if structural {
		updates["menu_type"] = view.MenuType
		updates["path"] = view.Path
		updates["component"] = view.Component
		updates["perm_code"] = view.PermCode
	}
	if req.TitleKey != nil {
		tk := strings.TrimSpace(*req.TitleKey)
		if tk != m.TitleKey {
			// 内置菜单的 i18n key 由种子维护（自建菜单可自由绑定语言包已有键）
			if m.Builtin == 1 {
				response.BadRequest(c, "内置菜单不允许修改国际化 key")
				return
			}
			updates["title_key"] = tk
		}
	}
	if req.Icon != nil {
		updates["icon"] = strings.TrimSpace(*req.Icon)
	}
	if req.SortOrder != nil {
		updates["sort_order"] = *req.SortOrder
	}
	if req.Visible != nil {
		if *req.Visible != 0 && *req.Visible != 1 {
			response.BadRequest(c, "visible 只能是 0 或 1")
			return
		}
		updates["visible"] = *req.Visible
	}
	if req.Status != nil {
		if *req.Status != 0 && *req.Status != 1 {
			response.BadRequest(c, "status 只能是 0 或 1")
			return
		}
		updates["status"] = *req.Status
	}
	if err := s.Store.Gorm().Model(&model.Menu{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		s.failDB(c, err)
		return
	}
	s.Store.Audit(model.AuditLog{
		TS: store.NowMS(), Operator: currentOperator(c), ClientIP: middleware.ClientIP(c),
		Action: "menu.update", Object: "menu", ObjectID: strconv.FormatUint(id, 10), After: m.Name,
	})
	response.OK(c, gin.H{"ok": true})
}

// MenuDelete 删除菜单节点（含其子树整体下移保护：有子节点先删子级），menu:write 权限。
// 内置菜单不可删除；被角色授权引用的按钮/菜单删除时级联清理关联记录。
// 路由：DELETE /api/menus/:id。
// 参数 c：Gin 上下文，URL 参数 id。
// 返回：200 返回 {"ok":true}；存在子节点或内置节点返回 400。
func (s *Server) MenuDelete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.BadRequest(c, "菜单 ID 非法")
		return
	}
	var m model.Menu
	if err := s.Store.Gorm().First(&m, id).Error; err != nil {
		response.NotFound(c, "菜单不存在")
		return
	}
	if m.Builtin == 1 {
		response.BadRequest(c, "内置菜单不可删除")
		return
	}
	var childCount int64
	if err := s.Store.Gorm().Model(&model.Menu{}).Where("parent_id = ?", id).Count(&childCount).Error; err != nil {
		s.failDB(c, err)
		return
	}
	if childCount > 0 {
		response.BadRequest(c, "存在子节点，请先删除子级")
		return
	}
	err = s.Store.Gorm().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("menu_id = ?", id).Delete(&model.RoleMenu{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&model.Menu{}).Error
	})
	if err != nil {
		s.failDB(c, err)
		return
	}
	s.Store.Audit(model.AuditLog{
		TS: store.NowMS(), Operator: currentOperator(c), ClientIP: middleware.ClientIP(c),
		Action: "menu.delete", Object: "menu", ObjectID: strconv.FormatUint(id, 10), After: m.Name,
	})
	response.OK(c, gin.H{"ok": true})
}

// isDescendant 判断 candidate 是否为 root 的子孙节点（含自身）。
// 参数 s：存储层；root：祖先节点 ID；candidate：候选子孙 ID。
// 返回 bool：true 表示 candidate 在 root 子树内。
func isDescendant(s *Server, root, candidate uint) bool {
	if root == candidate {
		return true
	}
	// 菜单树深度有限，按 parent 链向上爬即可
	current := candidate
	for i := 0; i < 32 && current > 0; i++ {
		var m model.Menu
		if err := s.Store.Gorm().Select("id", "parent_id").First(&m, current).Error; err != nil {
			return false
		}
		if m.ParentID == root {
			return true
		}
		current = m.ParentID
	}
	return false
}

// assembleMenu 把创建请求映射为菜单模型并做字段级规整。
// 参数 req：创建请求。
// 返回 (*model.Menu, string)：规整后的模型；第二个值为校验失败原因（空 = 通过基础校验）。
func assembleMenu(req *menuRequest) (*model.Menu, string) {
	m := &model.Menu{}
	if req.ParentID != nil {
		m.ParentID = *req.ParentID
	}
	if req.Name == nil || strings.TrimSpace(*req.Name) == "" {
		return nil, "菜单名称不能为空"
	}
	m.Name = strings.TrimSpace(*req.Name)
	if req.TitleKey != nil {
		m.TitleKey = strings.TrimSpace(*req.TitleKey)
	}
	if req.MenuType == nil || *req.MenuType == "" {
		m.MenuType = model.MenuTypeMenu
	} else {
		m.MenuType = *req.MenuType
	}
	if !validMenuTypes[m.MenuType] {
		return nil, "菜单类型非法"
	}
	if req.Path != nil {
		m.Path = strings.TrimSpace(*req.Path)
	}
	if req.Component != nil {
		m.Component = strings.TrimSpace(*req.Component)
	}
	if req.PermCode != nil {
		m.PermCode = strings.TrimSpace(*req.PermCode)
	}
	if req.Icon != nil {
		m.Icon = strings.TrimSpace(*req.Icon)
	}
	if req.SortOrder != nil {
		m.SortOrder = *req.SortOrder
	}
	if req.Visible != nil {
		m.Visible = *req.Visible
	} else {
		m.Visible = 1
	}
	if req.Status != nil {
		m.Status = *req.Status
	} else {
		m.Status = 1
	}
	return m, ""
}
