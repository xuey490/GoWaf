// 运行时插件管理接口：CRUD / 启停 / 测试执行 / 日志查询 / 热重载。
//
// 插件脚本为受限 Lua，事件落库后异步执行（见 internal/plugin）。管理面写操作
// 成功后调用 Reload 重建启用快照，与其它配置接口一致。
package handler

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gowaf/internal/admin/response"
	"gowaf/internal/plugin"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

var pluginNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,63}$`)

// pluginReq 新增/修改插件请求体（指针字段缺省表示不修改）。
type pluginReq struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Script      *string `json:"script"`
	Enabled     *int    `json:"enabled"`
	Permissions *string `json:"permissions"`
	HTTPHosts   *string `json:"httpHosts"`
	TimeoutMS   *int    `json:"timeoutMs"`
}

// pluginView 列表/详情视图：数据库字段 + 内存实时统计。
type pluginView struct {
	model.Plugin
	LiveRuns   int64  `json:"liveRuns"`
	LiveErrors int64  `json:"liveErrors"`
	LiveBans   int64  `json:"liveBans"`
	LiveError  string `json:"liveError"`
}

func (s *Server) pluginViewOf(row model.Plugin) pluginView {
	v := pluginView{Plugin: row}
	if s.Plugins != nil {
		st := s.Plugins.Stats(row.ID)
		v.LiveRuns, v.LiveErrors, v.LiveBans, v.LiveError = st.Runs, st.Errors, st.Bans, st.LastError
	}
	return v
}

// PluginList 查询全部插件（启用优先，按 ID 升序）。
// 路由：GET /api/plugins。
func (s *Server) PluginList(c *gin.Context) {
	var rows []model.Plugin
	if err := s.Store.Gorm().Order("enabled DESC, id ASC").Find(&rows).Error; err != nil {
		s.failDB(c, err)
		return
	}
	list := make([]pluginView, 0, len(rows))
	for _, r := range rows {
		list = append(list, s.pluginViewOf(r))
	}
	enabled := 0
	if s.Plugins != nil {
		enabled = s.Plugins.EnabledCount()
	}
	response.OK(c, gin.H{"list": list, "activeCount": enabled})
}

// PluginLogs 查询最近插件日志（内存环形缓冲，新→旧）。
// 路由：GET /api/plugins/logs?limit=200。
func (s *Server) PluginLogs(c *gin.Context) {
	limit := 200
	if s.Plugins == nil {
		response.OK(c, gin.H{"list": []plugin.LogEntry{}})
		return
	}
	response.OK(c, gin.H{"list": s.Plugins.Logs(limit)})
}

// PluginCreate 新增插件（默认禁用，需显式启用）。
// 路由：POST /api/plugins。
func (s *Server) PluginCreate(c *gin.Context) {
	var req pluginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体不合法: "+err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if !pluginNameRe.MatchString(name) {
		response.BadRequest(c, "name 需为 2~64 位小写字母/数字/-/_")
		return
	}
	script := ""
	if req.Script != nil {
		script = *req.Script
	}
	if err := plugin.ValidateScript(script); err != nil {
		response.BadRequest(c, "脚本校验失败: "+err.Error())
		return
	}
	perms, err := plugin.ValidatePerms(deref(req.Permissions))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	hosts, err := plugin.ValidateHosts(deref(req.HTTPHosts))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	timeout := plugin.DefaultTimeoutMS
	if req.TimeoutMS != nil {
		timeout = *req.TimeoutMS
	}
	if timeout < 50 || timeout > plugin.MaxTimeoutMS {
		response.BadRequest(c, "timeoutMs 需在 50~2000 之间")
		return
	}
	var n int64
	if err := s.Store.Gorm().Model(&model.Plugin{}).Where("name = ?", name).Count(&n).Error; err != nil {
		s.failDB(c, err)
		return
	}
	if n > 0 {
		response.BadRequest(c, "插件名已存在: "+name)
		return
	}
	en := 0
	if req.Enabled != nil && *req.Enabled != 0 {
		en = 1
	}
	now := store.NowMS()
	row := model.Plugin{
		Name: name, Description: strings.TrimSpace(deref(req.Description)),
		Script: script, Enabled: en, Permissions: perms, HTTPHosts: hosts,
		TimeoutMS: timeout, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.Store.Gorm().Create(&row).Error; err != nil {
		s.failDB(c, err)
		return
	}
	s.pluginReload()
	response.OK(c, s.pluginViewOf(row))
}

// PluginUpdate 修改插件（指针字段缺省不修改）。
// 路由：PUT /api/plugins/:id。
func (s *Server) PluginUpdate(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	var row model.Plugin
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "插件不存在")
		return
	}
	var req pluginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体不合法: "+err.Error())
		return
	}
	if req.Description != nil {
		row.Description = strings.TrimSpace(*req.Description)
	}
	if req.Script != nil {
		if err := plugin.ValidateScript(*req.Script); err != nil {
			response.BadRequest(c, "脚本校验失败: "+err.Error())
			return
		}
		row.Script = *req.Script
	}
	if req.Permissions != nil {
		perms, err := plugin.ValidatePerms(*req.Permissions)
		if err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		row.Permissions = perms
	}
	if req.HTTPHosts != nil {
		hosts, err := plugin.ValidateHosts(*req.HTTPHosts)
		if err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		row.HTTPHosts = hosts
	}
	if req.TimeoutMS != nil {
		if *req.TimeoutMS < 50 || *req.TimeoutMS > plugin.MaxTimeoutMS {
			response.BadRequest(c, "timeoutMs 需在 50~2000 之间")
			return
		}
		row.TimeoutMS = *req.TimeoutMS
	}
	if req.Enabled != nil {
		if *req.Enabled != 0 {
			row.Enabled = 1
		} else {
			row.Enabled = 0
		}
	}
	row.UpdatedAt = store.NowMS()
	if err := s.Store.Gorm().Save(&row).Error; err != nil {
		s.failDB(c, err)
		return
	}
	s.pluginReload()
	response.OK(c, s.pluginViewOf(row))
}

// PluginDelete 删除插件。
// 路由：DELETE /api/plugins/:id。
func (s *Server) PluginDelete(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	res := s.Store.Gorm().Delete(&model.Plugin{}, id)
	if res.Error != nil {
		s.failDB(c, res.Error)
		return
	}
	if res.RowsAffected == 0 {
		response.NotFound(c, "插件不存在")
		return
	}
	s.pluginReload()
	response.OK(c, gin.H{"deleted": res.RowsAffected})
}

// PluginToggle 启用/停用插件。
// 路由：POST /api/plugins/:id/toggle。
func (s *Server) PluginToggle(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	var row model.Plugin
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "插件不存在")
		return
	}
	next := 1
	if row.Enabled == 1 {
		next = 0
	}
	if next == 1 {
		if err := plugin.ValidateScript(row.Script); err != nil {
			response.BadRequest(c, "脚本校验失败，无法启用: "+err.Error())
			return
		}
	}
	if err := s.Store.Gorm().Model(&model.Plugin{}).Where("id = ?", id).
		Updates(map[string]any{"enabled": next, "updated_at": store.NowMS()}).Error; err != nil {
		s.failDB(c, err)
		return
	}
	s.pluginReload()
	response.OK(c, gin.H{"id": id, "enabled": next})
}

// pluginTestReq 测试执行请求：可传脚本/权限，或直接指定已存在插件 id。
type pluginTestReq struct {
	ID          uint   `json:"id"`
	Script      string `json:"script"`
	Permissions string `json:"permissions"`
	HTTPHosts   string `json:"httpHosts"`
	TimeoutMS   int    `json:"timeoutMs"`
	Event       *struct {
		Site     string `json:"site"`
		ClientIP string `json:"clientIp"`
		Country  string `json:"country"`
		Method   string `json:"method"`
		Host     string `json:"host"`
		Path     string `json:"path"`
		Query    string `json:"query"`
		Status   int    `json:"status"`
		Action   string `json:"action"`
		Score    int    `json:"score"`
		UA       string `json:"ua"`
	} `json:"event"`
}

// PluginTest 用样例事件试跑脚本（不写封禁表、不写统计），返回日志与错误。
// 路由：POST /api/plugins/test。
func (s *Server) PluginTest(c *gin.Context) {
	var req pluginTestReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "请求体不合法: "+err.Error())
		return
	}
	script, perms, hosts, timeout := req.Script, req.Permissions, req.HTTPHosts, req.TimeoutMS
	if req.ID > 0 && script == "" {
		var row model.Plugin
		if err := s.Store.Gorm().First(&row, req.ID).Error; err != nil {
			response.NotFound(c, "插件不存在")
			return
		}
		script, perms, hosts, timeout = row.Script, row.Permissions, row.HTTPHosts, row.TimeoutMS
	}
	if err := plugin.ValidateScript(script); err != nil {
		response.BadRequest(c, "脚本校验失败: "+err.Error())
		return
	}
	normPerms, err := plugin.ValidatePerms(perms)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	normHosts, err := plugin.ValidateHosts(hosts)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	ev := model.Event{
		TS: store.NowMS(), Site: "demo", ClientIP: "203.0.113.10", Country: "US",
		Method: "GET", Host: "demo.example.com", Path: "/login", Query: "id=1",
		Status: 403, Action: "block", Score: 80,
		Categories: `["sqli"]`, RuleIDs: `["sqli-union"]`,
		UA: "Mozilla/5.0", ReqID: "test-req", LatencyUS: 1200,
	}
	if e := req.Event; e != nil {
		if e.Site != "" {
			ev.Site = e.Site
		}
		if e.ClientIP != "" {
			ev.ClientIP = e.ClientIP
		}
		if e.Country != "" {
			ev.Country = e.Country
		}
		if e.Method != "" {
			ev.Method = e.Method
		}
		if e.Host != "" {
			ev.Host = e.Host
		}
		if e.Path != "" {
			ev.Path = e.Path
		}
		if e.Query != "" {
			ev.Query = e.Query
		}
		if e.Status != 0 {
			ev.Status = e.Status
		}
		if e.Action != "" {
			ev.Action = e.Action
		}
		if e.Score != 0 {
			ev.Score = e.Score
		}
		if e.UA != "" {
			ev.UA = e.UA
		}
	}
	logs, runErr := plugin.RunOnce(c.Request.Context(), script, normPerms, normHosts, timeout, ev)
	out := gin.H{"logs": logs, "ok": runErr == nil}
	if runErr != nil {
		out["error"] = runErr.Error()
	}
	response.OK(c, out)
}

// PluginReload 手动重建启用插件快照（改脚本后若未走 API 可调用）。
// 路由：POST /api/plugins/reload。
func (s *Server) PluginReload(c *gin.Context) {
	if err := s.pluginReloadErr(); err != nil {
		response.Internal(c, "重载失败: "+err.Error())
		return
	}
	n := 0
	if s.Plugins != nil {
		n = s.Plugins.EnabledCount()
	}
	response.OK(c, gin.H{"enabled": n})
}

func (s *Server) pluginReload() {
	_ = s.pluginReloadErr()
}

func (s *Server) pluginReloadErr() error {
	if s.Plugins == nil {
		return nil
	}
	return s.Plugins.Reload()
}

// parseIDParam 解析路径参数 :id（uint）。
func parseIDParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效的 ID")
		return 0, false
	}
	return uint(id), true
}
