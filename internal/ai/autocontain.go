package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"gowaf/internal/metrics"
	"gowaf/internal/store/model"
)

// AutoContainInput 自动接管封禁入参（eventId 与 ip 至少提供一个）。
type AutoContainInput struct {
	EventID uint   `json:"eventId"`
	IP      string `json:"ip"`
	Site    string `json:"site"`
	Source  string `json:"source"` // 触发来源（ai-tool / scheduled 等），仅用于审计
}

// AutoContainResult 自动接管封禁结果：banned 表示已封禁；skipped 时 reason 说明未达门槛的原因。
type AutoContainResult struct {
	Action       string  `json:"action"` // banned / skipped
	Banned       bool    `json:"banned"`
	IP           string  `json:"ip"`
	Site         string  `json:"site,omitempty"`
	Scope        string  `json:"scope,omitempty"`
	TTL          int64   `json:"ttlS,omitempty"`
	BanID        uint    `json:"banId,omitempty"`
	AssessmentID int64   `json:"assessmentId,omitempty"`
	Verdict      string  `json:"verdict,omitempty"`
	AttackType   string  `json:"attackType,omitempty"`
	Confidence   float64 `json:"confidence,omitempty"`
	Threshold    float64 `json:"threshold"`
	Reason       string  `json:"reason"`
}

// AutoBlockMinConfidenceSetting 读取自动接管置信度阈值（ai.auto_block.min_confidence）。
// 缺省或非法值回退 DefaultAutoBlockMinConfidence（0.6）。
func (s *Service) AutoBlockMinConfidenceSetting() float64 {
	raw := strings.TrimSpace(s.rt.Setting(KeyAutoBlockMinConf, ""))
	if raw == "" {
		return DefaultAutoBlockMinConfidence
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return DefaultAutoBlockMinConfidence
	}
	return NormalizeAutoBlockMinConfidence(v)
}

// AutoContain 对指定事件（或 IP 的最近可疑事件）执行「AI 评估 → 策略门禁 → 自动封禁」。
// 约束：自动接管开关开启、紧急停止关闭、预算未耗尽、未命中硬排除（白名单/内网/
// 控制台 IP/近 24h 误报）；评估须为 malicious、置信度 ≥ 阈值、证据非空、误报风险
// 非 high、类别在白名单；封禁始终为临时封禁（最长 24h，受自主等级收紧，作用域=站点）。
// 返回的 error 仅表示管线故障（AI 未启用、事件不存在、评估调用失败）；
// 未达门槛以 Action=skipped + Reason 返回，不视为错误。
func (s *Service) AutoContain(ctx context.Context, in AutoContainInput) (*AutoContainResult, error) {
	if !s.Enabled() {
		return nil, fmt.Errorf("AI 功能未启用：请先开启 ai.enabled 并配置服务商")
	}
	threshold := s.AutoBlockMinConfidenceSetting()
	res := &AutoContainResult{Action: "skipped", IP: strings.TrimSpace(in.IP), Site: strings.TrimSpace(in.Site), Threshold: threshold}
	if s.rt.SettingBool(KeyAutoBlockKill, false) {
		res.Reason = "紧急停止已开启（ai.auto_block.kill_switch=true），已暂停全部自动接管"
		return res, nil
	}
	if !s.rt.SettingBool(KeyAutoBlock, false) {
		res.Reason = "自动接管未开启：请先在控制台开启『自动接管封禁』（ai.auto_block.enabled=true）"
		return res, nil
	}

	// 1. 定位事件：显式 eventId 优先，否则取该 IP 最近一条非 pass 事件（无则最新事件）。
	var ev model.Event
	switch {
	case in.EventID > 0:
		if err := s.store.Gorm().WithContext(ctx).First(&ev, in.EventID).Error; err != nil {
			return nil, fmt.Errorf("事件不存在: %d", in.EventID)
		}
	case res.IP != "":
		q := s.store.Gorm().WithContext(ctx).Where("client_ip = ?", res.IP)
		if res.Site != "" {
			q = q.Where("site = ?", res.Site)
		}
		if err := q.Where("action <> ?", "pass").Order("ts DESC").First(&ev).Error; err != nil {
			if err2 := s.store.Gorm().WithContext(ctx).Where("client_ip = ?", res.IP).
				Order("ts DESC").First(&ev).Error; err2 != nil {
				return nil, fmt.Errorf("未找到 IP %s 的相关事件", res.IP)
			}
		}
	default:
		return nil, fmt.Errorf("缺少参数：eventId 或 ip 至少提供一个")
	}
	if res.IP == "" {
		res.IP = ev.ClientIP
	}
	if res.Site == "" {
		res.Site = ev.Site
	}

	// 2. 硬排除（白名单/私网/控制台管理 IP/近 24h 误报）。
	if s.hardExcluded(ctx, res.IP, res.Site) {
		res.Reason = "命中硬排除清单（私网/回环/白名单/控制台管理 IP/近 24 小时误报标记）"
		return res, nil
	}
	if !s.budget.AllowBan() {
		res.Reason = "自动封禁预算已用尽（ai.budget.daily_auto_bans / max_auto_bans_per_hour）"
		return res, nil
	}

	// 3. AI 评估：同 IP+路径模板 10 分钟内复用已有评估。
	source := in.Source
	if source == "" {
		source = "auto_contain"
	}
	ass, err := s.AssessEvent(ctx, ev, source)
	if err != nil {
		return nil, err
	}
	if ass == nil {
		var last model.AIAssessment
		if err := s.store.Gorm().WithContext(ctx).
			Where("ip = ? AND created_at >= ?", res.IP, nowMS()-10*60*1000).
			Order("id DESC").First(&last).Error; err == nil {
			ass = &last
		}
	}
	if ass == nil {
		res.Reason = "10 分钟内已评估过且未找到可复用评估记录，请稍后重试"
		return res, nil
	}
	res.AssessmentID = ass.ID
	res.Verdict = ass.Verdict
	res.AttackType = ass.AttackType
	res.Confidence = ass.Confidence

	// 4. 策略门禁（置信度阈值/证据/类别/误报风险/TTL 上限）。
	autonomy := s.rt.Setting(KeyAutonomy, AutonomyLow)
	allow, reason, ttl, scope := AutoContainGate(autonomy, ass, threshold, false)
	if s.hardExcluded(ctx, res.IP, res.Site) { // 评估期间状态可能变化，复查
		allow, reason = false, "命中硬排除清单（评估期间名单/误报状态变化）"
	}
	if !allow {
		res.Reason = reason
		return res, nil
	}

	// 5. 落封禁（临时、带依据）+ 审计。
	if res.Site == "" {
		scope = "global" // 事件无站点信息时退化为全局临时封禁
	}
	reasonText := fmt.Sprintf("AI 自动接管封禁：%s 置信度 %.2f（评估 #%d）", ass.AttackType, ass.Confidence, ass.ID)
	banID := s.CreateAIBan(ctx, res.IP, res.Site, scope, ttl, reasonText)
	if banID == 0 {
		res.Reason = "封禁失败：IP 可能命中白名单或写入封禁表失败"
		return res, nil
	}
	s.budget.AddBan()
	metrics.AIAutoBansTotal.WithLabelValues(ass.AttackType).Inc()
	detail, _ := json.Marshal(map[string]any{"banId": banID, "source": source, "threshold": threshold})
	_ = s.store.Gorm().Model(&model.AIAssessment{}).Where("id = ?", ass.ID).
		Updates(map[string]any{"status": "applied", "action_detail": string(detail)}).Error
	res.Action = "banned"
	res.Banned = true
	res.BanID = banID
	res.Scope = scope
	res.TTL = ttl
	res.Reason = reasonText
	return res, nil
}
