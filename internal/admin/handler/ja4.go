// JA4 指纹运营规则管理：对单个 TLS 客户端指纹做 block/allow/observe 三态处置。
//
// 相比全局 blocklist 逗号串（settings），本表支持规模化运营（无条数硬上限）、
// allow/observe 语义与来源标注（manual/event）；执行侧语义见 runtime.Ja4RuleFor
// 与 internal/edge 的 JA4 闸门。写操作成功后触发一次全量 Reload 让快照即时生效，
// 与 settings 保存路径一致（管理面低频写，代价可接受）。
package handler

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"

	"gowaf/internal/admin/response"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// ja4Categories 允许的指纹分类（与内置清单分类对齐，custom 供运营自归类）。
var ja4Categories = map[string]struct{}{
	"script": {}, "browser": {}, "malware": {}, "vpn": {}, "iot": {}, "system": {}, "custom": {},
}

// ja4Actions 允许的处置动作。
var ja4Actions = map[string]struct{}{
	"block": {}, "allow": {}, "observe": {},
}

// ja4RuleReq JA4 规则的新增/修改请求体；指针字段缺省表示不修改（更新场景）。
type ja4RuleReq struct {
	Fingerprint string  `json:"fingerprint"`
	Category    string  `json:"category"`
	Action      string  `json:"action"`
	Remark      *string `json:"remark"`
	Enabled     *int    `json:"enabled"`
}

// validJa4Fingerprint 校验 JA4 指纹格式：t13d1516h2_8daaf6152771_e5627efa2ab1，
// 三段下划线分隔、长度 10/12/12（与 settings 白名单 blocklist 的校验同规则）。
// 参数 fp：待校验指纹。
func validJa4Fingerprint(fp string) bool {
	parts := strings.Split(fp, "_")
	return len(parts) == 3 && len(parts[0]) == 10 && len(parts[1]) == 12 && len(parts[2]) == 12
}

// ja4Reload 写操作成功后的全量热加载（Reload 回调由 app 注入，测试场景为 nil）。
func (s *Server) ja4Reload() {
	if s.Reload != nil {
		_ = s.Reload(context.Background())
	}
}

// Ja4RuleList 查询全部 JA4 运营规则（启用优先，其后按更新时间倒序）。
// 路由：GET /api/ja4/rules（仅需登录；写操作由路由层 RequirePerm(policy:write) 把关）。
func (s *Server) Ja4RuleList(c *gin.Context) {
	var rows []model.Ja4Rule
	if err := s.Store.Gorm().Order("enabled DESC, updated_at DESC").Find(&rows).Error; err != nil {
		s.failDB(c, err)
		return
	}
	response.OK(c, gin.H{"list": rows})
}

// Ja4RuleCreate 新增一条指纹规则。
// 路由：POST /api/ja4/rules。指纹入库前统一小写（执行侧按小写索引）。
func (s *Server) Ja4RuleCreate(c *gin.Context) {
	var req ja4RuleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体不合法: "+err.Error())
		return
	}
	fp := strings.ToLower(strings.TrimSpace(req.Fingerprint))
	if !validJa4Fingerprint(fp) {
		response.BadRequest(c, "指纹格式应为 t13d1516h2_8daaf6152771_e5627efa2ab1")
		return
	}
	cat := strings.TrimSpace(req.Category)
	if cat == "" {
		cat = "custom"
	}
	if _, ok := ja4Categories[cat]; !ok {
		response.BadRequest(c, "category 不在允许范围（script/browser/malware/vpn/iot/system/custom）")
		return
	}
	act := req.Action
	if act == "" {
		act = "block"
	}
	if _, ok := ja4Actions[act]; !ok {
		response.BadRequest(c, "action 只允许 block/allow/observe")
		return
	}
	en := 1
	if req.Enabled != nil {
		en = *req.Enabled
	}
	var n int64
	if err := s.Store.Gorm().Model(&model.Ja4Rule{}).Where("fingerprint = ?", fp).Count(&n).Error; err != nil {
		s.failDB(c, err)
		return
	}
	if n > 0 {
		response.BadRequest(c, "指纹规则已存在: "+fp)
		return
	}
	now := store.NowMS()
	row := model.Ja4Rule{
		Fingerprint: fp, Category: cat, Action: act,
		Remark: strings.TrimSpace(deref(req.Remark)), Source: "manual",
		Enabled: en, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.Store.Gorm().Create(&row).Error; err != nil {
		s.failDB(c, err)
		return
	}
	s.ja4Reload()
	response.OK(c, row)
}

// Ja4RuleUpdate 修改一条指纹规则（部分字段更新，指针缺省不改）。
// 路由：PUT /api/ja4/rules/:fingerprint。
func (s *Server) Ja4RuleUpdate(c *gin.Context) {
	fp := strings.ToLower(strings.TrimSpace(c.Param("fingerprint")))
	if !validJa4Fingerprint(fp) {
		response.BadRequest(c, "指纹格式应为 t13d1516h2_8daaf6152771_e5627efa2ab1")
		return
	}
	var row model.Ja4Rule
	if err := s.Store.Gorm().Where("fingerprint = ?", fp).First(&row).Error; err != nil {
		response.NotFound(c, "指纹规则不存在: "+fp)
		return
	}
	var req ja4RuleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体不合法: "+err.Error())
		return
	}
	if req.Category != "" {
		if _, ok := ja4Categories[req.Category]; !ok {
			response.BadRequest(c, "category 不在允许范围")
			return
		}
		row.Category = req.Category
	}
	if req.Action != "" {
		if _, ok := ja4Actions[req.Action]; !ok {
			response.BadRequest(c, "action 只允许 block/allow/observe")
			return
		}
		row.Action = req.Action
	}
	if req.Remark != nil {
		row.Remark = strings.TrimSpace(*req.Remark)
	}
	if req.Enabled != nil {
		row.Enabled = *req.Enabled
	}
	row.UpdatedAt = store.NowMS()
	if err := s.Store.Gorm().Save(&row).Error; err != nil {
		s.failDB(c, err)
		return
	}
	s.ja4Reload()
	response.OK(c, row)
}

// Ja4RuleDelete 删除一条指纹规则。
// 路由：DELETE /api/ja4/rules/:fingerprint。
func (s *Server) Ja4RuleDelete(c *gin.Context) {
	fp := strings.ToLower(strings.TrimSpace(c.Param("fingerprint")))
	if !validJa4Fingerprint(fp) {
		response.BadRequest(c, "指纹格式应为 t13d1516h2_8daaf6152771_e5627efa2ab1")
		return
	}
	res := s.Store.Gorm().Where("fingerprint = ?", fp).Delete(&model.Ja4Rule{})
	if res.Error != nil {
		s.failDB(c, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		response.NotFound(c, "指纹规则不存在: "+fp)
		return
	}
	s.ja4Reload()
	response.OK(c, gin.H{"deleted": res.RowsAffected})
}

// ja4BanReq 事件页「按指纹封禁」请求体。
type ja4BanReq struct {
	Fingerprint string `json:"fingerprint"`
	Remark      string `json:"remark"`
}

// Ja4BanByFingerprint 一键把指纹处置为 block（source=event）。
// 已存在的规则被改为 block 并启用（保留分类，备注非空时覆盖）；不存在则新建。
// 路由：POST /api/ja4/ban。
func (s *Server) Ja4BanByFingerprint(c *gin.Context) {
	var req ja4BanReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体不合法: "+err.Error())
		return
	}
	fp := strings.ToLower(strings.TrimSpace(req.Fingerprint))
	if !validJa4Fingerprint(fp) {
		response.BadRequest(c, "指纹格式应为 t13d1516h2_8daaf6152771_e5627efa2ab1")
		return
	}
	now := store.NowMS()
	var row model.Ja4Rule
	err := s.Store.Gorm().Where("fingerprint = ?", fp).First(&row).Error
	if err != nil {
		row = model.Ja4Rule{
			Fingerprint: fp, Category: "custom", Action: "block",
			Remark: strings.TrimSpace(req.Remark), Source: "event",
			Enabled: 1, CreatedAt: now, UpdatedAt: now,
		}
		if err := s.Store.Gorm().Create(&row).Error; err != nil {
			s.failDB(c, err)
			return
		}
	} else {
		row.Action = "block"
		row.Source = "event"
		row.Enabled = 1
		if strings.TrimSpace(req.Remark) != "" {
			row.Remark = strings.TrimSpace(req.Remark)
		}
		row.UpdatedAt = now
		if err := s.Store.Gorm().Save(&row).Error; err != nil {
			s.failDB(c, err)
			return
		}
	}
	s.ja4Reload()
	response.OK(c, gin.H{"fingerprint": fp, "action": "block"})
}

// deref 空安全解引用字符串指针。
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
