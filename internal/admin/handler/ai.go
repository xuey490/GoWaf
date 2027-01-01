package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gowaf/internal/admin/middleware"
	"gowaf/internal/admin/response"
	"gowaf/internal/ai"
	"gowaf/internal/llm"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// ===== AI 助手控制面（/api/ai/*）=====
// ===== 设置 / 对话 / 评估 / 建议 / 用量 =====

// AiSettingsGet 助手行为设置（ai.* 键合并默认值）。
// 路由：GET /api/ai/settings。
func (s *Server) AiSettingsGet(c *gin.Context) {
	out := ai.DefaultSettings()
	for k, v := range s.RT.Settings() {
		if strings.HasPrefix(k, "ai.") {
			if v != "" {
				out[k] = v
			}
		}
	}
	response.OK(c, gin.H{"settings": out})
}

// AiSettingsUpdate 保存 ai.* 设置（白名单键），保存后热加载并刷新预算。
// 路由：PUT /api/ai/settings（ai:manage）。body: {settings:{k:v}}。
func (s *Server) AiSettingsUpdate(c *gin.Context) {
	var in struct {
		Settings map[string]string `json:"settings"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.Settings) == 0 {
		response.BadRequest(c, "settings 不能为空")
		return
	}
	now := store.NowMS()
	saved := 0
	for k, v := range in.Settings {
		if !ai.AllowedSetting(k) {
			response.BadRequest(c, "不支持的设置键: "+k)
			return
		}
		if k == ai.KeyAutonomy && v != ai.AutonomyLow && v != ai.AutonomyMedium && v != ai.AutonomyHigh && v != ai.AutonomyGod {
			response.BadRequest(c, "autonomy 只允许 low/medium/high/god")
			return
		}
		if k == ai.KeyAutoBlockMinConf {
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil || f < 0.5 || f > 1 {
				response.BadRequest(c, "ai.auto_block.min_confidence 只允许 0.5~1.0")
				return
			}
			v = strconv.FormatFloat(f, 'f', -1, 64)
		}
		row := model.Setting{Key: k, Value: v, UpdatedAt: now}
		if err := s.Store.Gorm().Save(&row).Error; err != nil {
			response.Internal(c, "保存失败: "+k)
			return
		}
		saved++
	}
	if err := s.Reload(c.Request.Context()); err != nil {
		response.Internal(c, "设置已保存但热加载失败: "+err.Error())
		return
	}
	if s.AIFS != nil {
		s.AIFS.RefreshBudget()
	}
	c.Set(middleware.CtxAuditObj, "ai_settings")
	response.OK(c, gin.H{"saved": saved})
}

// AiAutoBlockGet 自动接管配置（从 ai.* 键裁剪）。
// 路由：GET /api/ai/auto-block/config。
func (s *Server) AiAutoBlockGet(c *gin.Context) {
	keys := []string{ai.KeyAutoBlock, ai.KeyAutoBlockMinConf, ai.KeyAutoBlockKill, ai.KeyAnomalyEnabled, ai.KeyAutonomy,
		ai.KeyBudgetAutoBans, ai.KeyBudgetHourly, ai.KeyAutoTriage, ai.KeyAutoTriageScore}
	out := map[string]string{}
	for _, k := range keys {
		out[k] = s.RT.Setting(k, ai.DefaultSettings()[k])
	}
	response.OK(c, gin.H{"config": out})
}

// AiAutoBlockUpdate 自动接管配置（复用 ai.* 白名单写路径）。
// 路由：PUT /api/ai/auto-block/config（ai:manage）。
func (s *Server) AiAutoBlockUpdate(c *gin.Context) {
	var in struct {
		Config map[string]string `json:"config"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.Config) == 0 {
		response.BadRequest(c, "config 不能为空")
		return
	}
	c.Request.Body = io.NopCloser(strings.NewReader(mustSettingsJSON(in.Config)))
	c.Request.Header.Set("Content-Type", "application/json")
	s.AiSettingsUpdate(c)
}

// mustSettingsJSON 把 map 包成 {settings:{...}} JSON。
func mustSettingsJSON(m map[string]string) string {
	b, _ := json.Marshal(map[string]any{"settings": m})
	return string(b)
}

// AiChat 对话：Accept: text/event-stream 时流式返回，否则聚合为一次性 JSON。
// 路由：POST /api/ai/chat（ai:operate）。
func (s *Server) AiChat(c *gin.Context) {
	svc := s.aiReady()
	if svc == nil || !svc.Enabled() {
		response.BadRequest(c, "AI 功能未启用：请先开启 ai.enabled 并配置服务商")
		return
	}
	var in ai.ChatInput
	if err := c.ShouldBindJSON(&in); err != nil || strings.TrimSpace(in.Text) == "" {
		response.BadRequest(c, "text 不能为空")
		return
	}
	in.Site = model.Compact(in.Site, 64)
	operator := c.GetString(middleware.CtxUserName)
	_ = operator

	if !isSSERequest(c) {
		var text strings.Builder
		var tools []map[string]any
		var done ai.ChatFrame
		err := svc.Chat(c.Request.Context(), in, func(f ai.ChatFrame) {
			switch f.Type {
			case "delta":
				text.WriteString(f.Text)
			case "tool", "tool_result":
				tools = append(tools, map[string]any{"type": f.Type, "toolName": f.ToolName, "toolArgs": f.ToolArgs, "toolOutput": f.ToolOutput, "decision": f.Decision})
			case "done":
				done = f
			case "error":
				_ = f
			}
		})
		if err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		resp := gin.H{
			"conversationId": done.ConversationID,
			"text":           text.String(),
			"tools":          tools,
			"stepsExhausted": done.StepsExhausted,
		}
		if done.Usage != nil {
			resp["usage"] = done.Usage
		}
		response.OK(c, resp)
		return
	}

	// SSE 路径
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	flusher, canFlush := c.Writer.(http.Flusher)
	if canFlush {
		flusher.Flush()
	}
	writeFrame := func(f ai.ChatFrame) {
		b, _ := json.Marshal(f)
		_, _ = c.Writer.Write([]byte("data: " + string(b) + "\n\n"))
		if canFlush {
			flusher.Flush()
		}
	}
	writeFrame(ai.ChatFrame{Type: "delta", Text: ""}) // 触发响应头下发
	if err := svc.Chat(c.Request.Context(), in, writeFrame); err != nil {
		writeFrame(ai.ChatFrame{Type: "error", Message: err.Error()})
	}
}

// isSSERequest 判断客户端是否要求流式响应。
func isSSERequest(c *gin.Context) bool {
	return strings.Contains(c.GetHeader("Accept"), "text/event-stream")
}

// AiConversationList 会话列表：带 current/size 查询参数时分页返回
// {records,current,size,total}（支持 keyword 按标题模糊搜索）；不带则兼容旧版
// 直接返回最近 100 条数组。
// 路由：GET /api/ai/conversations。
func (s *Server) AiConversationList(c *gin.Context) {
	keyword := strings.TrimSpace(c.Query("keyword"))
	if c.Query("current") != "" || c.Query("size") != "" {
		current, _ := strconv.Atoi(c.DefaultQuery("current", "1"))
		size, _ := strconv.Atoi(c.DefaultQuery("size", "10"))
		if current < 1 {
			current = 1
		}
		if size < 1 {
			size = 10
		}
		if size > 50 {
			size = 50
		}
		base := func() *gorm.DB {
			q := s.Store.Gorm().Model(&model.AIConversation{})
			if keyword != "" {
				q = q.Where("title LIKE ?", "%"+keyword+"%")
			}
			return q
		}
		var total int64
		if err := base().Count(&total).Error; err != nil {
			response.Internal(c, "查询失败")
			return
		}
		rows := make([]model.AIConversation, 0, size)
		if err := base().Order("updated_at DESC").Offset((current - 1) * size).Limit(size).
			Find(&rows).Error; err != nil {
			response.Internal(c, "查询失败")
			return
		}
		response.OK(c, gin.H{"records": rows, "current": current, "size": size, "total": total})
		return
	}
	var rows []model.AIConversation
	if err := s.Store.Gorm().Order("updated_at DESC").Limit(100).Find(&rows).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	response.OK(c, rows)
}

// AiConversationMessages 会话消息。
// 路由：GET /api/ai/conversations/:id/messages。
func (s *Server) AiConversationMessages(c *gin.Context) {
	id := c.Param("id")
	var rows []model.AIMessage
	if err := s.Store.Gorm().Where("conversation_id = ?", id).Order("id").Limit(500).Find(&rows).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	response.OK(c, rows)
}

// AiConversationDelete 删除会话。
// 路由：DELETE /api/ai/conversations/:id（ai:operate）。
func (s *Server) AiConversationDelete(c *gin.Context) {
	id := c.Param("id")
	if err := s.Store.Gorm().Where("conversation_id = ?", id).Delete(&model.AIMessage{}).Error; err != nil {
		response.Internal(c, "删除失败")
		return
	}
	if err := s.Store.Gorm().Where("id = ?", id).Delete(&model.AIConversation{}).Error; err != nil {
		response.Internal(c, "删除失败")
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AiConversationClear 清空全部历史（图 1「清除历史」）。
// 路由：DELETE /api/ai/conversations（ai:operate）。
func (s *Server) AiConversationClear(c *gin.Context) {
	if err := s.Store.Gorm().Where("1 = 1").Delete(&model.AIMessage{}).Error; err != nil {
		response.Internal(c, "删除失败")
		return
	}
	if err := s.Store.Gorm().Where("1 = 1").Delete(&model.AIConversation{}).Error; err != nil {
		response.Internal(c, "删除失败")
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_conversations")
	response.OK(c, gin.H{"ok": true})
}

// AiAssess 发起评估（单事件）。
// 路由：POST /api/ai/assess（ai:operate）。body: {eventId}。
func (s *Server) AiAssess(c *gin.Context) {
	svc := s.aiReady()
	if svc == nil {
		response.Internal(c, "AI 子系统未就绪")
		return
	}
	var in struct {
		EventID uint `json:"eventId"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.EventID == 0 {
		response.BadRequest(c, "eventId 必填")
		return
	}
	var ev model.Event
	if err := s.Store.Gorm().First(&ev, in.EventID).Error; err != nil {
		response.NotFound(c, "事件不存在")
		return
	}
	row, err := svc.AssessEvent(c.Request.Context(), ev, "manual")
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if row == nil {
		response.OK(c, gin.H{"skipped": true, "reason": "10 分钟内已评估过同 IP 同路径"})
		return
	}
	response.OK(c, row)
}

// AiAssessmentList 评估列表（verdict/status/ip/event 过滤 + 分页）。
// 路由：GET /api/ai/assessments。
func (s *Server) AiAssessmentList(c *gin.Context) {
	q := s.Store.Gorm().Model(&model.AIAssessment{})
	if v := c.Query("verdict"); v != "" {
		q = q.Where("verdict = ?", v)
	}
	if v := c.Query("status"); v != "" {
		q = q.Where("status = ?", v)
	}
	if v := c.Query("ip"); v != "" {
		q = q.Where("ip = ?", v)
	}
	if v := c.Query("eventId"); v != "" {
		q = q.Where("event_id = ?", v)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	current, size := pageParams(c)
	var rows []model.AIAssessment
	if err := q.Order("id DESC").Offset((current - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	response.OK(c, response.NewPage(rows, current, size, total))
}

// AiAssessmentDismiss 标记评估为误报/忽略（进入反馈集，影响自动封禁硬排除）。
// 路由：POST /api/ai/assessments/:id/dismiss（ai:operate）。body: {mark}。
func (s *Server) AiAssessmentDismiss(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var in struct {
		Mark string `json:"mark"`
	}
	_ = c.ShouldBindJSON(&in)
	status := "false_positive"
	if in.Mark == "dismissed" {
		status = "dismissed"
	}
	res := s.Store.Gorm().Model(&model.AIAssessment{}).Where("id = ?", id).
		Updates(map[string]any{"status": status})
	if res.Error != nil {
		response.Internal(c, "更新失败")
		return
	}
	if res.RowsAffected == 0 {
		response.NotFound(c, "评估不存在")
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_assessment")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, gin.H{"ok": true, "status": status})
}

// AiAssessmentApply 按评估建议人工执行封禁（ip:ban；跳过 AI 门禁，仅保留白名单复查）。
// 路由：POST /api/ai/assessments/:id/apply。
func (s *Server) AiAssessmentApply(c *gin.Context) {
	svc := s.aiReady()
	if svc == nil {
		response.Internal(c, "AI 子系统未就绪")
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIAssessment
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "评估不存在")
		return
	}
	if row.Recommended != "ban" {
		response.BadRequest(c, "该评估建议不是 ban")
		return
	}
	ttl := row.BanTTLS
	if ttl <= 0 {
		ttl = 3600
	}
	scope := "site"
	site := row.Site
	if site == "" {
		scope = "global"
	}
	reason := fmt.Sprintf("AI 评估 #%d：%s 置信度 %.2f（人工确认）", row.ID, row.AttackType, row.Confidence)
	banID := svc.CreateAIBan(c.Request.Context(), row.IP, site, scope, ttl, reason)
	if banID == 0 {
		response.BadRequest(c, "封禁失败（IP 可能在白名单或参数非法）")
		return
	}
	detail, _ := json.Marshal(map[string]any{"banId": banID, "by": "manual"})
	_ = s.Store.Gorm().Model(&row).Updates(map[string]any{
		"status": "applied", "action_detail": string(detail),
	}).Error
	c.Set(middleware.CtxAuditObj, "ai_assessment")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, gin.H{"ok": true, "banId": banID})
}

// AiProposalList 建议列表。
// 路由：GET /api/ai/proposals。
func (s *Server) AiProposalList(c *gin.Context) {
	q := s.Store.Gorm().Model(&model.AIRuleProposal{})
	if v := c.Query("status"); v != "" {
		q = q.Where("status = ?", v)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	current, size := pageParams(c)
	var rows []model.AIRuleProposal
	if err := q.Order("id DESC").Offset((current - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	response.OK(c, response.NewPage(rows, current, size, total))
}

// AiProposalAction 建议审批动作（approve/reject/promote/rollback）。
// 路由：POST /api/ai/proposals/:id/{action}（rule:write）。
func (s *Server) AiProposalAction(c *gin.Context) {
	svc := s.aiReady()
	if svc == nil {
		response.Internal(c, "AI 子系统未就绪")
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	action := c.Param("action")
	reviewer := c.GetString(middleware.CtxUserName)
	if reviewer == "" {
		reviewer = "api-token"
	}
	var err error
	switch action {
	case "approve":
		err = svc.ApplyProposal(c.Request.Context(), int64(id), reviewer)
	case "reject":
		err = svc.RejectProposal(c.Request.Context(), int64(id), reviewer)
	case "promote":
		err = svc.PromoteProposal(c.Request.Context(), int64(id), reviewer)
	case "rollback":
		err = svc.RollbackProposal(c.Request.Context(), int64(id), reviewer)
	default:
		response.NotFound(c, "未知动作")
		return
	}
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_proposal")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, gin.H{"ok": true, "action": action})
}

// AiToolCallList 工具调用审计（ai_tool_calls）。
// 路由：GET /api/ai/tool-calls（audit:read）。
func (s *Server) AiToolCallList(c *gin.Context) {
	q := s.Store.Gorm().Model(&model.AIToolCall{})
	var total int64
	if err := q.Count(&total).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	current, size := pageParams(c)
	var rows []model.AIToolCall
	if err := q.Order("id DESC").Offset((current - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	response.OK(c, response.NewPage(rows, current, size, total))
}

// AiRuleOptAnalyze 规则体检：扫描零命中/高噪规则，产出停用/降分建议。
// 路由：POST /api/ai/ruleopt/analyze（ai:operate）。
func (s *Server) AiRuleOptAnalyze(c *gin.Context) {
	svc := s.aiReady()
	if svc == nil {
		response.Internal(c, "AI 子系统未就绪")
		return
	}
	rows, err := svc.AnalyzeRules(c.Request.Context(), c.GetString(middleware.CtxUserName))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_ruleopt")
	response.OK(c, gin.H{"created": len(rows), "proposals": rows})
}

// AiUsage 用量（按天/服务商/模型，最近 90 天）。
// 路由：GET /api/ai/usage。
func (s *Server) AiUsage(c *gin.Context) {
	var rows []model.AIUsageDaily
	if err := s.Store.Gorm().Order("day DESC, tokens_in DESC").Limit(500).Find(&rows).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	response.OK(c, rows)
}

// aiReady 校验 AI 子系统就绪（服务已装配且主密钥可用）。
func (s *Server) aiReady() *ai.Service {
	if s.AIFS == nil || !s.AIFS.AdapterReady() {
		return nil
	}
	return s.AIFS
}

// AiVendors 厂商目录（添加服务商下拉数据源）。
// 路由：GET /api/ai/vendors（登录即可）。
func (s *Server) AiVendors(c *gin.Context) {
	response.OK(c, gin.H{"vendors": llm.Vendors()})
}

// providerDTO 服务商返回结构：在模型字段上补掩码（APIKeySet/APIKeyMasked/
// ModelCount/DefaultModel 均为 model.AIProvider 的 gorm:"-" 字段）。
type providerDTO struct {
	model.AIProvider
}

// providerToDTO 补充掩码字段。
func (s *Server) providerToDTO(p model.AIProvider) providerDTO {
	mask := ""
	if s.AIFS != nil && s.AIFS.AdapterReady() {
		if key, err := s.AIFS.Adapter().KeyFor(&p); err == nil {
			mask = llm.MaskKey(key)
		} else {
			mask = "****（解密失败）"
		}
	}
	dto := providerDTO{AIProvider: p}
	dto.APIKeySet = p.APIKeyEnc != ""
	dto.APIKeyMasked = mask
	return dto
}

// AiProviderList 服务商列表（含模型数与默认模型）。
// 路由：GET /api/ai/providers。
func (s *Server) AiProviderList(c *gin.Context) {
	var rows []model.AIProvider
	if err := s.Store.Gorm().Order("id").Find(&rows).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	out := make([]providerDTO, 0, len(rows))
	for _, p := range rows {
		dto := s.providerToDTO(p)
		s.Store.Gorm().Model(&model.AIModel{}).Where("provider_id = ? AND enabled = 1", p.ID).
			Count(&dto.ModelCount)
		var dm model.AIModel
		if err := s.Store.Gorm().Where("provider_id = ? AND enabled = 1 AND is_default = 1", p.ID).
			First(&dm).Error; err == nil {
			dto.DefaultModel = dm.ModelID
		}
		out = append(out, dto)
	}
	response.OK(c, out)
}

// aiProviderInput 服务商创建/更新入参。apiKey 为指针：nil=保留原值，
// 空串=清空，非空=设置新值（图 2 的编辑语义）。
type aiProviderInput struct {
	Name         string  `json:"name"`
	Vendor       string  `json:"vendor"`
	Protocol     string  `json:"protocol"`
	BaseURL      string  `json:"baseUrl"`
	ModelsURL    string  `json:"modelsUrl"`
	APIKey       *string `json:"apiKey"`
	Proxy        string  `json:"proxy"`
	AllowPrivate *bool   `json:"allowPrivate"`
	ExtraHeaders string  `json:"extraHeaders"`
	Enabled      *int    `json:"enabled"`
}

// validateProviderInput 校验协议与 Base URL（SSRF 守卫）。
func (s *Server) validateProviderInput(in *aiProviderInput) (string, string, error) {
	vendor := strings.TrimSpace(in.Vendor)
	info, known := llm.Vendor(vendor)
	protocol := strings.TrimSpace(in.Protocol)
	if protocol == "" {
		if known {
			protocol = info.Protocol
		} else {
			protocol = llm.ProtocolOpenAIChat
		}
	}
	if protocol != llm.ProtocolOpenAIChat && protocol != llm.ProtocolOpenAIResponses && protocol != llm.ProtocolAnthropic {
		return "", "", fmt.Errorf("未知请求协议: %s", protocol)
	}
	base := strings.TrimSpace(in.BaseURL)
	if base == "" && known {
		base = info.BaseURL
	}
	allowPrivate := in.AllowPrivate != nil && *in.AllowPrivate
	if !allowPrivate && known {
		allowPrivate = info.AllowPrivate
	}
	norm, err := llm.ValidateBaseURL(base, allowPrivate)
	if err != nil {
		return "", "", err
	}
	if protocol == llm.ProtocolOpenAIResponses && known && !info.ResponsesCapable && vendor != llm.VendorCustom {
		return "", "", fmt.Errorf("厂商 %s 建议使用 Chat Completions 协议", info.Label)
	}
	return protocol, norm, nil
}

// AiProviderCreate 新建服务商；密钥先落行再按行 ID 加密回填（AAD 绑定 ID）。
// 路由：POST /api/ai/providers（ai:manage）。
func (s *Server) AiProviderCreate(c *gin.Context) {
	var in aiProviderInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "参数不合法")
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		response.BadRequest(c, "名称不能为空")
		return
	}
	protocol, base, err := s.validateProviderInput(&in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	vc := s.aiReady()
	if vc == nil {
		response.Internal(c, "AI 子系统未就绪（主密钥不可用）")
		return
	}
	now := store.NowMS()
	allowPrivate := 0
	if in.AllowPrivate != nil && *in.AllowPrivate {
		allowPrivate = 1
	} else if info, known := llm.Vendor(strings.TrimSpace(in.Vendor)); known && info.AllowPrivate && in.AllowPrivate == nil {
		allowPrivate = 1
	}
	row := model.AIProvider{
		Name: model.Compact(in.Name, 64), Vendor: strings.TrimSpace(in.Vendor),
		Protocol: protocol, BaseURL: base, ModelsURL: strings.TrimSpace(in.ModelsURL),
		Proxy: strings.TrimSpace(in.Proxy), AllowPrivate: allowPrivate,
		ExtraHeaders: normalizeHeaders(in.ExtraHeaders),
		Enabled:      1, LastTestOK: -1, CreatedAt: now, UpdatedAt: now,
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	if err := s.Store.Gorm().Create(&row).Error; err != nil {
		response.Internal(c, "保存失败")
		return
	}
	if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" {
		enc, err := vc.Adapter().Crypto.Encrypt(strings.TrimSpace(*in.APIKey), fmt.Sprintf("provider|%d|%s", row.ID, row.KeyID))
		if err == nil {
			_ = s.Store.Gorm().Model(&row).Update("api_key_enc", enc).Error
		}
	}
	c.Set(middleware.CtxAuditObj, "ai_provider")
	c.Set(middleware.CtxAuditID, strconv.FormatUint(uint64(row.ID), 10))
	response.OK(c, s.providerToDTO(row))
}

// normalizeHeaders 校验并规整自定义头 JSON（非法输入回退空对象）。
func normalizeHeaders(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "{}"
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// AiProviderUpdate 更新服务商；apiKey nil 保留、空串清空、非空重置。
// 路由：PUT /api/ai/providers/:id（ai:manage）。
func (s *Server) AiProviderUpdate(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIProvider
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "服务商不存在")
		return
	}
	var in aiProviderInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "参数不合法")
		return
	}
	if in.Name != "" {
		row.Name = model.Compact(in.Name, 64)
	}
	if in.Vendor != "" {
		row.Vendor = strings.TrimSpace(in.Vendor)
	}
	if in.Protocol != "" || in.BaseURL != "" {
		protocol, base, err := s.validateProviderInput(&in)
		if err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		if in.Protocol != "" {
			row.Protocol = protocol
		}
		if in.BaseURL != "" {
			row.BaseURL = base
		}
	}
	if in.ModelsURL != "" {
		row.ModelsURL = strings.TrimSpace(in.ModelsURL)
	}
	if in.Proxy != "" {
		row.Proxy = strings.TrimSpace(in.Proxy)
	}
	if in.AllowPrivate != nil {
		if *in.AllowPrivate {
			row.AllowPrivate = 1
		} else {
			row.AllowPrivate = 0
		}
	}
	if in.ExtraHeaders != "" {
		row.ExtraHeaders = normalizeHeaders(in.ExtraHeaders)
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	vc := s.aiReady()
	if in.APIKey != nil && vc != nil {
		v := strings.TrimSpace(*in.APIKey)
		if v == "" {
			row.APIKeyEnc = ""
		} else {
			enc, err := vc.Adapter().Crypto.Encrypt(v, fmt.Sprintf("provider|%d|%s", row.ID, row.KeyID))
			if err != nil {
				response.Internal(c, "密钥加密失败")
				return
			}
			row.APIKeyEnc = enc
		}
	}
	row.UpdatedAt = store.NowMS()
	if err := s.Store.Gorm().Save(&row).Error; err != nil {
		response.Internal(c, "保存失败")
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_provider")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, s.providerToDTO(row))
}

// AiProviderToggle 启停服务商。
// 路由：PATCH /api/ai/providers/:id/toggle（ai:manage）。
func (s *Server) AiProviderToggle(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIProvider
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "服务商不存在")
		return
	}
	enabled := 1
	if row.Enabled == 1 {
		enabled = 0
	}
	if err := s.Store.Gorm().Model(&row).Updates(map[string]any{"enabled": enabled, "updated_at": store.NowMS()}).Error; err != nil {
		response.Internal(c, "保存失败")
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_provider")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, gin.H{"enabled": enabled})
}

// AiProviderDelete 删除服务商（级联模型；默认设置一并清理）。
// 路由：DELETE /api/ai/providers/:id（ai:manage）。
func (s *Server) AiProviderDelete(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIProvider
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "服务商不存在")
		return
	}
	if err := s.Store.Gorm().Delete(&row).Error; err != nil { // 外键级联删除模型
		response.Internal(c, "删除失败")
		return
	}
	// 默认设置指向该服务商时清空
	if s.rtDefaultProviderID() == row.ID {
		_ = s.Store.Gorm().Where("`key` IN (?)", []string{"ai.default_provider", "ai.default_model"}).
			Delete(&model.Setting{}).Error
	}
	c.Set(middleware.CtxAuditObj, "ai_provider")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, gin.H{"ok": true})
}

// rtDefaultProviderID 读取默认服务商设置（0=未设置）。
func (s *Server) rtDefaultProviderID() uint {
	n, _ := strconv.Atoi(s.RT.Setting("ai.default_provider", ""))
	return uint(n)
}

// AiProviderTest 连通性测试：对默认/指定模型发一条极短对话。
// 路由：POST /api/ai/providers/:id/test（ai:manage）。body 可选 {modelId}。
func (s *Server) AiProviderTest(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIProvider
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "服务商不存在")
		return
	}
	var in struct {
		ModelID string `json:"modelId"`
	}
	_ = c.ShouldBindJSON(&in)
	modelID := strings.TrimSpace(in.ModelID)
	if modelID == "" {
		var dm model.AIModel
		if err := s.Store.Gorm().Where("provider_id = ? AND enabled = 1 AND is_default = 1", row.ID).
			First(&dm).Error; err == nil {
			modelID = dm.ModelID
		}
	}
	if modelID == "" {
		var fm model.AIModel
		if err := s.Store.Gorm().Where("provider_id = ? AND enabled = 1", row.ID).First(&fm).Error; err == nil {
			modelID = fm.ModelID
		}
	}
	// 仍无模型：自动拉取一次目录再取首个（首次添加即测试的体验，无需先点刷新）
	if modelID == "" {
		ad := s.aiReady()
		if ad == nil {
			response.Internal(c, "AI 子系统未就绪")
			return
		}
		if _, _, _, uerr := s.upsertModels(c.Request.Context(), &row, ad); uerr == nil {
			var fm model.AIModel
			if err := s.Store.Gorm().Where("provider_id = ? AND enabled = 1", row.ID).
				Order("is_default DESC, id").First(&fm).Error; err == nil {
				modelID = fm.ModelID
			}
		}
	}
	if modelID == "" {
		response.BadRequest(c, "该服务商还没有可用模型：拉取失败请检查 Base URL / 模型列表地址 / API Key，或手动添加模型 ID")
		return
	}
	hc, err := llm.BuildHTTPClient(row.Proxy, row.AllowPrivate == 1, 60*time.Second)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	ad := s.aiReady()
	if ad == nil {
		response.Internal(c, "AI 子系统未就绪")
		return
	}
	lm, err := ad.Adapter().LanguageModel(&row, modelID, hc)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	latency, err := llm.TestChat(c.Request.Context(), lm, row.Vendor, modelID, 60*time.Second)
	row.LastTestAt = store.NowMS()
	row.LastError = ""
	row.LastTestOK = 1
	if err != nil {
		row.LastTestOK = 0
		row.LastError = model.Compact(err.Error(), 255)
	}
	_ = s.Store.Gorm().Model(&row).Updates(map[string]any{
		"last_test_at": row.LastTestAt, "last_test_ok": row.LastTestOK, "last_error": row.LastError,
	}).Error
	if err != nil {
		response.OK(c, gin.H{"ok": false, "latencyMs": latency, "error": err.Error()})
		return
	}
	response.OK(c, gin.H{"ok": true, "latencyMs": latency, "model": modelID})
}

// upsertModels 拉取并落库服务商模型目录：新增 catalog、恢复重新出现的、停用消失的。
// 供「刷新模型」与「测试（无模型时自动拉取）」共用。
// 返回 (目录条数, 新增条数, 停用条数, 错误)。
func (s *Server) upsertModels(ctx context.Context, row *model.AIProvider, ad *ai.Service) (int, int, int, error) {
	hc, err := llm.BuildHTTPClient(row.Proxy, row.AllowPrivate == 1, 30*time.Second)
	if err != nil {
		return 0, 0, 0, err
	}
	list, err := llm.ListModels(ctx, row, ad.Adapter(), hc)
	if err != nil {
		return 0, 0, 0, err
	}
	now := store.NowMS()
	added, missing := 0, 0
	seen := map[string]bool{}
	for _, m := range list {
		seen[m.ID] = true
		var exist model.AIModel
		err := s.Store.Gorm().Where("provider_id = ? AND model_id = ?", row.ID, m.ID).First(&exist).Error
		if err != nil {
			row2 := model.AIModel{ProviderID: row.ID, ModelID: m.ID, DisplayName: m.DisplayName,
				Source: "catalog", Enabled: 1, CreatedAt: now, UpdatedAt: now}
			if e := s.Store.Gorm().Create(&row2).Error; e == nil {
				added++
			}
		} else if exist.Source == "catalog" && exist.Enabled == 0 {
			_ = s.Store.Gorm().Model(&exist).Updates(map[string]any{"enabled": 1, "updated_at": now}).Error
		}
	}
	// 目录来源但本次拉取消失的：停用（不物理删，保留默认标记）
	var olds []model.AIModel
	_ = s.Store.Gorm().Where("provider_id = ? AND source = ?", row.ID, "catalog").Find(&olds).Error
	for _, o := range olds {
		if !seen[o.ModelID] && o.Enabled == 1 {
			_ = s.Store.Gorm().Model(&o).Updates(map[string]any{"enabled": 0, "updated_at": now}).Error
			missing++
		}
	}
	return len(list), added, missing, nil
}

// AiModelRefresh 刷新模型列表：目录源 upsert，消失的目录模型停用。
// 路由：POST /api/ai/providers/:id/models/refresh（ai:manage）。
func (s *Server) AiModelRefresh(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIProvider
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "服务商不存在")
		return
	}
	ad := s.aiReady()
	if ad == nil {
		response.Internal(c, "AI 子系统未就绪")
		return
	}
	total, added, disabled, err := s.upsertModels(c.Request.Context(), &row, ad)
	if err != nil {
		response.OK(c, gin.H{"ok": false, "error": err.Error()})
		return
	}
	response.OK(c, gin.H{"ok": true, "total": total, "added": added, "disabled": disabled})
}

// AiModelList 模型列表（图 1 展开区）。
// 路由：GET /api/ai/models?providerId=&keyword=。
func (s *Server) AiModelList(c *gin.Context) {
	q := s.Store.Gorm().Model(&model.AIModel{})
	if pid, err := strconv.ParseUint(c.Query("providerId"), 10, 64); err == nil && pid > 0 {
		q = q.Where("provider_id = ?", pid)
	}
	if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("model_id LIKE ? OR display_name LIKE ?", like, like)
	}
	var rows []model.AIModel
	if err := q.Order("is_default DESC, id").Limit(500).Find(&rows).Error; err != nil {
		response.Internal(c, "查询失败")
		return
	}
	response.OK(c, rows)
}

// aiModelInput 模型手动添加/更新入参。
type aiModelInput struct {
	ProviderID    uint   `json:"providerId"`
	ModelID       string `json:"modelId"`
	DisplayName   string `json:"displayName"`
	Enabled       *int   `json:"enabled"`
	SupportsTools *int   `json:"supportsTools"`
}

// AiModelCreate 手动添加模型（图 1「手动添加模型 ID」）。
// 路由：POST /api/ai/models（ai:manage）。
func (s *Server) AiModelCreate(c *gin.Context) {
	var in aiModelInput
	if err := c.ShouldBindJSON(&in); err != nil || in.ProviderID == 0 || strings.TrimSpace(in.ModelID) == "" {
		response.BadRequest(c, "providerId 与 modelId 必填")
		return
	}
	var p model.AIProvider
	if err := s.Store.Gorm().First(&p, in.ProviderID).Error; err != nil {
		response.NotFound(c, "服务商不存在")
		return
	}
	var exist model.AIModel
	if err := s.Store.Gorm().Where("provider_id = ? AND model_id = ?", in.ProviderID, in.ModelID).
		First(&exist).Error; err == nil {
		response.BadRequest(c, "模型已存在")
		return
	}
	now := store.NowMS()
	row := model.AIModel{
		ProviderID: in.ProviderID, ModelID: model.Compact(strings.TrimSpace(in.ModelID), 128),
		DisplayName: model.Compact(in.DisplayName, 128), Source: "manual", Enabled: 1,
		SupportsTools: 1, CreatedAt: now, UpdatedAt: now,
	}
	if in.SupportsTools != nil {
		row.SupportsTools = *in.SupportsTools
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	if err := s.Store.Gorm().Create(&row).Error; err != nil {
		response.Internal(c, "保存失败")
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_model")
	c.Set(middleware.CtxAuditID, strconv.FormatUint(uint64(row.ID), 10))
	response.OK(c, row)
}

// AiModelUpdate 修改展示名/启用/工具支持。
// 路由：PUT /api/ai/models/:id（ai:manage）。
func (s *Server) AiModelUpdate(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIModel
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "模型不存在")
		return
	}
	var in aiModelInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "参数不合法")
		return
	}
	if in.DisplayName != "" {
		row.DisplayName = model.Compact(in.DisplayName, 128)
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	if in.SupportsTools != nil {
		row.SupportsTools = *in.SupportsTools
	}
	row.UpdatedAt = store.NowMS()
	if err := s.Store.Gorm().Save(&row).Error; err != nil {
		response.Internal(c, "保存失败")
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_model")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, row)
}

// AiModelToggle 启停模型。
// 路由：PATCH /api/ai/models/:id/toggle（ai:manage）。
func (s *Server) AiModelToggle(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIModel
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "模型不存在")
		return
	}
	enabled := 1
	if row.Enabled == 1 {
		enabled = 0
	}
	if err := s.Store.Gorm().Model(&row).Updates(map[string]any{"enabled": enabled, "updated_at": store.NowMS()}).Error; err != nil {
		response.Internal(c, "保存失败")
		return
	}
	response.OK(c, gin.H{"enabled": enabled})
}

// AiModelDefault 设为默认（同服务商下唯一）。
// 路由：PUT /api/ai/models/:id/default（ai:manage）。
func (s *Server) AiModelDefault(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIModel
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "模型不存在")
		return
	}
	_ = s.Store.Gorm().Model(&model.AIModel{}).
		Where("provider_id = ? AND is_default = 1", row.ProviderID).
		Update("is_default", 0).Error
	if err := s.Store.Gorm().Model(&row).Updates(map[string]any{"is_default": 1, "enabled": 1, "updated_at": store.NowMS()}).Error; err != nil {
		response.Internal(c, "保存失败")
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_model")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, gin.H{"ok": true})
}

// AiModelTest 单模型连通性测试。
// 路由：POST /api/ai/models/:id/test（ai:manage）。
func (s *Server) AiModelTest(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var mrow model.AIModel
	if err := s.Store.Gorm().First(&mrow, id).Error; err != nil {
		response.NotFound(c, "模型不存在")
		return
	}
	var prow model.AIProvider
	if err := s.Store.Gorm().First(&prow, mrow.ProviderID).Error; err != nil {
		response.NotFound(c, "服务商不存在")
		return
	}
	hc, err := llm.BuildHTTPClient(prow.Proxy, prow.AllowPrivate == 1, 60*time.Second)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	ad := s.aiReady()
	if ad == nil {
		response.Internal(c, "AI 子系统未就绪")
		return
	}
	lm, err := ad.Adapter().LanguageModel(&prow, mrow.ModelID, hc)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	latency, terr := llm.TestChat(c.Request.Context(), lm, prow.Vendor, mrow.ModelID, 60*time.Second)
	updates := map[string]any{"last_test_at": store.NowMS(), "last_error": ""}
	ok := terr == nil
	if !ok {
		updates["last_error"] = model.Compact(terr.Error(), 255)
	}
	_ = s.Store.Gorm().Model(&mrow).Updates(updates).Error
	if !ok {
		response.OK(c, gin.H{"ok": false, "latencyMs": latency, "error": terr.Error()})
		return
	}
	response.OK(c, gin.H{"ok": true, "latencyMs": latency})
}

// AiModelDelete 删除模型（目录源允许删除；默认模型被删则清默认设置）。
// 路由：DELETE /api/ai/models/:id（ai:manage）。
func (s *Server) AiModelDelete(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row model.AIModel
	if err := s.Store.Gorm().First(&row, id).Error; err != nil {
		response.NotFound(c, "模型不存在")
		return
	}
	if err := s.Store.Gorm().Delete(&row).Error; err != nil {
		response.Internal(c, "删除失败")
		return
	}
	c.Set(middleware.CtxAuditObj, "ai_model")
	c.Set(middleware.CtxAuditID, c.Param("id"))
	response.OK(c, gin.H{"ok": true})
}
