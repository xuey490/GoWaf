package handler

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gowaf/internal/admin/middleware"
	"gowaf/internal/admin/response"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// 角色管理接口：CRUD + 菜单授权 + 角色下的用户数量统计。
// 写接口统一要求 role:write 权限码。

// roleCodePattern 角色码格式：小写字母开头，2~32 位小写字母/数字/下划线。
var roleCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)

// RoleList 返回角色列表（分页），附带每个角色的授权菜单数与绑定用户数。
// 路由：GET /api/roles（需登录：用户页绑定角色、角色下拉选择都需要读）。
// 参数 c：Gin 上下文，查询参数 current/size 分页，keyword 模糊匹配名称/角色码，status 过滤启用状态。
// 返回：200 返回分页结构 records/total。
func (s *Server) RoleList(c *gin.Context) {
	current, size := pageParams(c)
	kw := strings.TrimSpace(c.Query("keyword"))

	q := s.Store.Gorm().Model(&model.Role{})
	if kw != "" {
		q = q.Where("name LIKE ? OR code LIKE ?", "%"+kw+"%", "%"+kw+"%")
	}
	if st := c.Query("status"); st != "" {
		q = q.Where("status = ?", st)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		s.failDB(c, err)
		return
	}
	var roles []model.Role
	if err := q.Order("builtin DESC, id ASC").Offset((current - 1) * size).Limit(size).Find(&roles).Error; err != nil {
		s.failDB(c, err)
		return
	}

	// 一次聚合查询取全部角色的统计量，避免 N+1
	menuCount := map[uint]int64{}
	userCount := map[uint]int64{}
	var rows []struct {
		RoleID uint
		Cnt    int64
	}
	if err := s.Store.Gorm().Model(&model.RoleMenu{}).
		Select("role_id, COUNT(*) AS cnt").Group("role_id").Scan(&rows).Error; err == nil {
		for _, r := range rows {
			menuCount[r.RoleID] = r.Cnt
		}
	}
	rows = nil
	if err := s.Store.Gorm().Model(&model.User{}).Where("deleted_at = 0").
		Select("role_id, COUNT(*) AS cnt").Group("role_id").Scan(&rows).Error; err == nil {
		for _, r := range rows {
			userCount[r.RoleID] = r.Cnt
		}
	}

	records := make([]gin.H, 0, len(roles))
	for _, r := range roles {
		records = append(records, gin.H{
			"id":        r.ID,
			"name":      r.Name,
			"code":      r.Code,
			"remark":    r.Remark,
			"builtin":   r.Builtin,
			"status":    r.Status,
			"menuCount": menuCount[r.ID],
			"userCount": userCount[r.ID],
			"createdAt": r.CreatedAt,
			"updatedAt": r.UpdatedAt,
		})
	}
	response.OK(c, response.NewPage(records, current, size, total))
}

// RoleAll 返回全部启用角色的精简列表（下拉选择用，不分页）。
// 路由：GET /api/roles/all（需登录）。
// 返回：200 返回 [{id,name,code,builtin}]。
func (s *Server) RoleAll(c *gin.Context) {
	var roles []model.Role
	if err := s.Store.Gorm().Where("status = 1").Order("builtin DESC, id ASC").Find(&roles).Error; err != nil {
		s.failDB(c, err)
		return
	}
	list := make([]gin.H, 0, len(roles))
	for _, r := range roles {
		list = append(list, gin.H{"id": r.ID, "name": r.Name, "code": r.Code, "builtin": r.Builtin})
	}
	response.OK(c, list)
}

// ===== 角色写操作 =====

type roleRequest struct {
	Name   *string `json:"name"`
	Code   *string `json:"code"`
	Remark *string `json:"remark"`
	Status *int    `json:"status"`
}

// RoleCreate 新增角色，role:write 权限。
// 路由：POST /api/roles。
// 参数 c：Gin 上下文，JSON 请求体 {name, code, remark, status}。
// 返回：200 返回新角色 ID；角色码非法或重复返回 400。
func (s *Server) RoleCreate(c *gin.Context) {
	var req roleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体非法")
		return
	}
	name := strings.TrimSpace(deref(req.Name))
	if name == "" || len(name) > 64 {
		response.BadRequest(c, "角色名称需 1~64 字符")
		return
	}
	code := strings.TrimSpace(deref(req.Code))
	if !roleCodePattern.MatchString(code) {
		response.BadRequest(c, "角色码需小写字母开头，仅含小写字母/数字/下划线，2~32 位")
		return
	}
	var n int64
	if err := s.Store.Gorm().Model(&model.Role{}).Where("code = ?", code).Count(&n).Error; err != nil {
		s.failDB(c, err)
		return
	}
	if n > 0 {
		response.BadRequest(c, "角色码已存在")
		return
	}
	status := 1
	if req.Status != nil {
		status = *req.Status
	}
	if status != 0 && status != 1 {
		response.BadRequest(c, "status 只能是 0 或 1")
		return
	}
	r := model.Role{
		Name:      name,
		Code:      code,
		Remark:    strings.TrimSpace(deref(req.Remark)),
		Status:    status,
		CreatedAt: store.NowMS(),
		UpdatedAt: store.NowMS(),
	}
	if err := s.Store.Gorm().Create(&r).Error; err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			response.BadRequest(c, "角色码已存在")
			return
		}
		s.failDB(c, err)
		return
	}
	s.Store.Audit(model.AuditLog{
		TS: store.NowMS(), Operator: currentOperator(c), ClientIP: middleware.ClientIP(c),
		Action: "role.create", Object: "role", ObjectID: strconv.FormatUint(uint64(r.ID), 10), After: r.Code,
	})
	response.OK(c, gin.H{"id": r.ID})
}

// RoleUpdate 修改角色基本信息，role:write 权限。
// 路由：PUT /api/roles/:id。
// 参数 c：Gin 上下文，URL 参数 id；JSON 请求体字段均可选。
// 返回：200 返回 {"ok":true}；内置角色不允许改角色码，角色码重复返回 400。
func (s *Server) RoleUpdate(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.BadRequest(c, "角色 ID 非法")
		return
	}
	var req roleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体非法")
		return
	}
	var r model.Role
	if err := s.Store.Gorm().First(&r, id).Error; err != nil {
		response.NotFound(c, "角色不存在")
		return
	}
	updates := map[string]any{"updated_at": store.NowMS()}
	if req.Name != nil {
		updates["name"] = strings.TrimSpace(*req.Name)
	}
	if req.Remark != nil {
		updates["remark"] = strings.TrimSpace(*req.Remark)
	}
	if req.Status != nil {
		if *req.Status != 0 && *req.Status != 1 {
			response.BadRequest(c, "status 只能是 0 或 1")
			return
		}
		if r.Code == "admin" && *req.Status != 1 {
			response.BadRequest(c, "内置 admin 角色不允许停用")
			return
		}
		updates["status"] = *req.Status
	}
	if req.Code != nil {
		code := strings.TrimSpace(*req.Code)
		if code != r.Code {
			if r.Builtin == 1 {
				response.BadRequest(c, "内置角色不允许修改角色码")
				return
			}
			if !roleCodePattern.MatchString(code) {
				response.BadRequest(c, "角色码需小写字母开头，仅含小写字母/数字/下划线，2~32 位")
				return
			}
			var n int64
			if err := s.Store.Gorm().Model(&model.Role{}).Where("code = ? AND id <> ?", code, id).Count(&n).Error; err != nil {
				s.failDB(c, err)
				return
			}
			if n > 0 {
				response.BadRequest(c, "角色码已存在")
				return
			}
			updates["code"] = code
		}
	}
	if err := s.Store.Gorm().Model(&model.Role{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		s.failDB(c, err)
		return
	}
	s.Store.Audit(model.AuditLog{
		TS: store.NowMS(), Operator: currentOperator(c), ClientIP: middleware.ClientIP(c),
		Action: "role.update", Object: "role", ObjectID: strconv.FormatUint(id, 10), After: r.Code,
	})
	response.OK(c, gin.H{"ok": true})
}

// RoleDelete 删除角色，role:write 权限。
// 内置角色与仍有用户绑定的角色不可删除。
// 路由：DELETE /api/roles/:id。
// 参数 c：Gin 上下文，URL 参数 id。
// 返回：200 返回 {"ok":true}；内置/被占用返回 400。
func (s *Server) RoleDelete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.BadRequest(c, "角色 ID 非法")
		return
	}
	var r model.Role
	if err := s.Store.Gorm().First(&r, id).Error; err != nil {
		response.NotFound(c, "角色不存在")
		return
	}
	if r.Builtin == 1 {
		response.BadRequest(c, "内置角色不可删除")
		return
	}
	var users int64
	if err := s.Store.Gorm().Model(&model.User{}).Where("deleted_at = 0 AND role_id = ?", id).Count(&users).Error; err != nil {
		s.failDB(c, err)
		return
	}
	if users > 0 {
		response.BadRequest(c, "仍有用户绑定该角色，请先解绑")
		return
	}
	err = s.Store.Gorm().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("role_id = ?", id).Delete(&model.RoleMenu{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&model.Role{}).Error
	})
	if err != nil {
		s.failDB(c, err)
		return
	}
	s.Store.Audit(model.AuditLog{
		TS: store.NowMS(), Operator: currentOperator(c), ClientIP: middleware.ClientIP(c),
		Action: "role.delete", Object: "role", ObjectID: strconv.FormatUint(id, 10), After: r.Code,
	})
	response.OK(c, gin.H{"ok": true})
}

// RoleMenusGet 返回角色已授权的菜单 ID 列表。
// 路由：GET /api/roles/:id/menus（需登录）。
// 返回：200 返回 {"menuIds":[...]}。
func (s *Server) RoleMenusGet(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.BadRequest(c, "角色 ID 非法")
		return
	}
	ids, err := s.Store.RoleMenuIDs(uint(id))
	if err != nil {
		s.failDB(c, err)
		return
	}
	if ids == nil {
		ids = []uint{}
	}
	response.OK(c, gin.H{"menuIds": ids})
}

// RoleMenusSet 全量重设角色的菜单授权（目录/菜单/按钮任意子集），role:write 权限。
// 路由：PUT /api/roles/:id/menus。
// 参数 c：Gin 上下文，URL 参数 id，JSON 请求体 {menuIds:[...]}。
// 返回：200 返回 {"ok":true}；menuIds 含不存在节点返回 400。
func (s *Server) RoleMenusSet(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.BadRequest(c, "角色 ID 非法")
		return
	}
	var req struct {
		MenuIDs []uint `json:"menuIds"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体非法")
		return
	}
	var r model.Role
	if err := s.Store.Gorm().First(&r, id).Error; err != nil {
		response.NotFound(c, "角色不存在")
		return
	}
	// 校验全部菜单 ID 真实存在，避免脏数据混进授权表
	if len(req.MenuIDs) > 0 {
		var n int64
		if err := s.Store.Gorm().Model(&model.Menu{}).
			Where("id IN ?", req.MenuIDs).Count(&n).Error; err != nil {
			s.failDB(c, err)
			return
		}
		if int(n) != len(req.MenuIDs) {
			response.BadRequest(c, "存在无效的菜单 ID")
			return
		}
	}
	if err := s.Store.SetRoleMenus(uint(id), req.MenuIDs); err != nil {
		s.failDB(c, err)
		return
	}
	s.Store.Audit(model.AuditLog{
		TS: store.NowMS(), Operator: currentOperator(c), ClientIP: middleware.ClientIP(c),
		Action: "role.assign_menus", Object: "role", ObjectID: strconv.FormatUint(id, 10),
		After: r.Code,
	})
	response.OK(c, gin.H{"ok": true})
}
