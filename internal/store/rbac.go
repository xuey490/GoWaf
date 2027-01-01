package store

import (
	"encoding/json"
	"sort"

	"gorm.io/gorm"

	"gowaf/internal/store/model"
)

// RBAC 权限解析：用户有效权限 = 绑定角色关联菜单（含按钮）上的 perm_code 集合
// ∪ 用户 buttons 列的直授权限；role=admin（或绑定 admin 角色）拥有全部权限。
//
// 每次校验实时查库：SQLite 为本地单机库、查询走索引且菜单总量小（百级），
// 不值得为它引入缓存失效复杂度；控制面请求频率也远低于数据面。
//
// 决策入口只有 EffectivePerms 一个：RequirePerm 中间件与 /api/user/info
// 都从它取权限集合，保证「前端按钮显隐」与「后端接口拦截」看到同一份答案。

// EffectivePerms 计算用户的有效权限码集合。
// 参数 u：用户记录（需含 ID/Role/RoleID/Buttons）。
// 返回 map[string]bool：权限码到是否持有的映射；admin 角色返回 AllButtons 全集。
// 查库失败时返回已解析的部分结果（直授权限始终包含），调用方按需记日志。
func (s *Store) EffectivePerms(u *model.User) map[string]bool {
	perms := make(map[string]bool, 16)
	// 直授权限（旧字段，向后兼容）：始终并入
	for _, b := range decodeButtons(u.Buttons) {
		perms[b] = true
	}
	// admin 旧角色字段直接放行全集，兼容历史数据与升级过渡期
	if u.Role == "admin" {
		for _, b := range AllButtons {
			perms[b] = true
		}
		return perms
	}
	if u.RoleID == 0 {
		return perms
	}
	// 角色关联菜单上的全部权限码（菜单门禁码 + 按钮码）
	var codes []string
	if err := s.gorm.Model(&model.Menu{}).
		Joins("JOIN sys_role_menus rm ON rm.menu_id = sys_menus.id").
		Where("rm.role_id = ? AND sys_menus.status = 1 AND sys_menus.perm_code <> ''", u.RoleID).
		Distinct().Pluck("perm_code", &codes).Error; err != nil {
		return perms
	}
	for _, c := range codes {
		perms[c] = true
	}
	// 绑定了 admin 内置角色：全集放行
	var n int64
	if err := s.gorm.Model(&model.Role{}).
		Where("id = ? AND code = 'admin' AND status = 1", u.RoleID).
		Count(&n).Error; err == nil && n > 0 {
		for _, b := range AllButtons {
			perms[b] = true
		}
	}
	return perms
}

// HasPerm 判断用户是否持有指定权限码。
// 参数 u：用户记录；perm：权限码。
// 返回 bool：持有返回 true。
func (s *Store) HasPerm(u *model.User, perm string) bool {
	return s.EffectivePerms(u)[perm]
}

// RoleMenuIDs 返回角色已授权的菜单 ID 列表。
// 参数 roleID：角色 ID。
// 返回 ([]uint, error)：菜单 ID 列表；查询失败时返回错误。
func (s *Store) RoleMenuIDs(roleID uint) ([]uint, error) {
	var ids []uint
	err := s.gorm.Model(&model.RoleMenu{}).Where("role_id = ?", roleID).
		Pluck("menu_id", &ids).Error
	return ids, err
}

// SetRoleMenus 全量重设角色的菜单授权：先清空再写入。
// 参数 roleID：角色 ID；menuIDs：授权菜单 ID 全集（空切片 = 清空授权）。
// 返回 error：事务内任一步失败时返回错误并回滚。
func (s *Store) SetRoleMenus(roleID uint, menuIDs []uint) error {
	return s.gorm.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("role_id = ?", roleID).Delete(&model.RoleMenu{}).Error; err != nil {
			return err
		}
		for _, id := range menuIDs {
			if err := tx.Create(&model.RoleMenu{RoleID: roleID, MenuID: id}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// RoleMenusForUser 返回用户（按其绑定角色）被授权的可见菜单节点集合，
// 不含按钮：按钮只贡献权限码，不进路由与菜单栏。admin 角色返回全部启用的
// 目录/菜单/外链。结果按 parent 升序、sort_order 升序排列，树形装配由上层完成。
// 参数 u：用户记录。
// 返回 ([]model.Menu, error)：授权菜单列表；查询失败时返回错误。
func (s *Store) RoleMenusForUser(u *model.User) ([]model.Menu, error) {
	q := s.gorm.Where("status = 1 AND menu_type <> ?", model.MenuTypeButton).
		Order("parent_id ASC, sort_order ASC, id ASC")
	// admin 角色或旧 admin 字段：全部可见
	isAdmin := u.Role == "admin"
	if !isAdmin && u.RoleID > 0 {
		var n int64
		if err := s.gorm.Model(&model.Role{}).
			Where("id = ? AND code = 'admin' AND status = 1", u.RoleID).Count(&n).Error; err == nil && n > 0 {
			isAdmin = true
		}
	}
	if !isAdmin {
		if u.RoleID == 0 {
			// 未绑定角色：没有可访问菜单（仅剩登录后的基础页），返回空集
			return []model.Menu{}, nil
		}
		q = q.Joins("JOIN sys_role_menus rm ON rm.menu_id = sys_menus.id").
			Where("rm.role_id = ?", u.RoleID)
	}
	var menus []model.Menu
	if err := q.Find(&menus).Error; err != nil {
		return nil, err
	}
	// 补齐祖先目录链：只授权叶子页面时，其父目录自动可见（仅作菜单容器，
	// 不并入 EffectivePerms 的权限码，避免「看见页面」意外放大成「拥有权限」）。
	out := s.fillAncestors(menus)
	// 祖先补齐会追加到尾部，重新按展示顺序稳定排序
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ParentID != out[j].ParentID {
			return out[i].ParentID < out[j].ParentID
		}
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// fillAncestors 补齐菜单列表缺失的祖先节点（含目录），返回按层级排序的完整集合。
func (s *Store) fillAncestors(menus []model.Menu) []model.Menu {
	inList := make(map[uint]bool, len(menus))
	needParents := make(map[uint]bool, len(menus))
	for _, m := range menus {
		inList[m.ID] = true
		if m.ParentID > 0 {
			needParents[m.ParentID] = true
		}
	}
	out := menus
	// 菜单树深度有限，逐层向上取父节点，直到没有新的祖先
	for range 16 {
		if len(needParents) == 0 {
			break
		}
		ids := make([]uint, 0, len(needParents))
		for pid := range needParents {
			if !inList[pid] {
				ids = append(ids, pid)
			}
		}
		if len(ids) == 0 {
			break
		}
		var parents []model.Menu
		if err := s.gorm.Where("id IN ?", ids).Find(&parents).Error; err != nil {
			return out
		}
		nextNeed := make(map[uint]bool, len(parents))
		for _, p := range parents {
			if !inList[p.ID] {
				inList[p.ID] = true
				out = append(out, p)
			}
			if p.ParentID > 0 && !inList[p.ParentID] {
				nextNeed[p.ParentID] = true
			}
		}
		needParents = nextNeed
	}
	return out
}

// decodeButtons 解析用户 buttons 列（JSON 数组字符串），非法输入返回 nil。
func decodeButtons(raw string) []string {
	var out []string
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}
