package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// 规则 ID 命名约束：ai-<类别>-<短横线 slug>，与评估 schema 一致。
var ruleIDRe = regexp.MustCompile(`^ai-[a-z0-9]+-[a-z0-9-]+$`)

// 合法检测目标与动作。
var (
	targetSet = map[string]bool{"path": true, "query": true, "body": true, "header": true, "cookie": true, "ua": true}
	actionSet = map[string]bool{"block": true, "challenge": true, "log": true}
)

// validateRuleDef 校验建议规则：ID 命名、RE2 可编译、keywords 非空、
// score/targets/action 取值。未通过的建议在评估阶段就被丢弃。
func validateRuleDef(d ruleDef) error {
	if !ruleIDRe.MatchString(d.ID) {
		return fmt.Errorf("规则 ID 必须形如 ai-<类别>-<slug>: %s", d.ID)
	}
	if strings.TrimSpace(d.Name) == "" {
		return fmt.Errorf("规则名称为空")
	}
	if len(d.Keywords) == 0 {
		return fmt.Errorf("keywords 不能为空（AC 预筛闸门）")
	}
	for _, k := range d.Keywords {
		if strings.TrimSpace(k) == "" {
			return fmt.Errorf("keywords 含空白项")
		}
	}
	if len(d.Targets) == 0 {
		return fmt.Errorf("targets 不能为空")
	}
	for _, t := range d.Targets {
		if !targetSet[t] {
			return fmt.Errorf("非法 target: %s", t)
		}
	}
	if d.Score < 1 || d.Score > 100 {
		return fmt.Errorf("score 必须在 1-100")
	}
	if !actionSet[d.Action] {
		return fmt.Errorf("非法 action: %s", d.Action)
	}
	if _, err := regexp.Compile("(?i)" + d.Pattern); err != nil {
		return fmt.Errorf("pattern 编译失败(RE2): %w", err)
	}
	return nil
}

// benignFPCheck 用同站点最近 200 条放行事件的路径+查询串跑建议正则，
// 统计误伤数。超过设置上限的建议不允许进入审批。
func (s *Service) benignFPCheck(ctx context.Context, d ruleDef, site string) (int, error) {
	re, err := regexp.Compile("(?i)" + d.Pattern)
	if err != nil {
		return 0, err
	}
	q := s.store.Gorm().WithContext(ctx).Model(&model.Event{}).
		Where("action = ?", "pass").Order("ts DESC").Limit(200)
	if site != "" {
		q = q.Where("site = ?", site)
	}
	var rows []model.Event
	if err := q.Select("path, query").Find(&rows).Error; err != nil {
		return 0, err
	}
	hits := 0
	for _, r := range rows {
		text := r.Path + "?" + r.Query
		if re.MatchString(text) {
			hits++
		}
	}
	return hits, nil
}

// ProposeFromAssessment 从评估生成规则建议（type=add）：校验 + 良性样本检查 + 落库。
func (s *Service) ProposeFromAssessment(ctx context.Context, assessmentID int64, by string) (*model.AIRuleProposal, error) {
	var ass model.AIAssessment
	if err := s.store.Gorm().WithContext(ctx).First(&ass, assessmentID).Error; err != nil {
		return nil, fmt.Errorf("评估不存在: %d", assessmentID)
	}
	if strings.TrimSpace(ass.ProposedRule) == "" {
		return nil, fmt.Errorf("该评估没有可用的规则建议（模型建议缺失或校验未过）")
	}
	var d ruleDef
	if err := json.Unmarshal([]byte(ass.ProposedRule), &d); err != nil {
		return nil, fmt.Errorf("解析建议规则失败: %w", err)
	}
	if err := validateRuleDef(d); err != nil {
		return nil, err
	}
	var exists int64
	_ = s.store.Gorm().WithContext(ctx).Model(&model.Rule{}).Where("id = ?", d.ID).Count(&exists).Error
	if exists > 0 {
		return nil, fmt.Errorf("规则 ID 已存在: %s", d.ID)
	}
	fp, err := s.benignFPCheck(ctx, d, ass.Site)
	if err != nil {
		return nil, err
	}
	maxFP := s.rt.SettingInt(KeyRuleMaxFP, 1)
	if fp > maxFP {
		return nil, fmt.Errorf("良性样本误伤 %d 超过上限 %d，建议已拒绝", fp, maxFP)
	}
	after, _ := json.Marshal(d)
	evidence, _ := json.Marshal(map[string]any{"benignFPHits": fp, "maxFP": maxFP})
	now := store.NowMS()
	row := &model.AIRuleProposal{
		Type: "add", RuleID: d.ID, After: string(after),
		Rationale:    model.Compact(ass.Summary, 500),
		TestEvidence: string(evidence),
		AssessmentID: ass.ID, Status: "pending", CreatedBy: by,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.Gorm().Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

// ApplyProposal 审批应用：插入规则（观察模式 mode=log）并热加载。
func (s *Service) ApplyProposal(ctx context.Context, id int64, reviewer string) error {
	return s.applyProposal(ctx, id, reviewer, "log")
}

// applyProposal 落规则行 + reload + 更新建议状态。
func (s *Service) applyProposal(ctx context.Context, id int64, reviewer, mode string) error {
	var p model.AIRuleProposal
	if err := s.store.Gorm().WithContext(ctx).First(&p, id).Error; err != nil {
		return fmt.Errorf("建议不存在: %d", id)
	}
	if p.Status != "pending" && p.Status != "observing" {
		return fmt.Errorf("建议状态 %s 不允许应用", p.Status)
	}
	// add：新建观察规则；disable：停用目标规则；modify：按 after.score 降分
	switch p.Type {
	case "add":
		var d ruleDef
		if err := json.Unmarshal([]byte(p.After), &d); err != nil {
			return fmt.Errorf("解析建议规则失败: %w", err)
		}
		if err := validateRuleDef(d); err != nil {
			return err
		}
		rule := model.Rule{
			ID: d.ID, Name: d.Name, Category: d.Category, Score: d.Score,
			Targets:  strings.Join(d.Targets, ","),
			Keywords: mustJSON(d.Keywords), Pattern: d.Pattern,
			Action: d.Action, Enabled: 1, Builtin: 0, Priority: 100,
			Remark: model.Compact("AI 建议 #"+fmt.Sprint(p.ID)+"："+d.Remark, 255),
			Source: "ai", Vendor: "ai", Version: "1", Group: d.Category, Mode: mode,
			UpdatedAt: store.NowMS(),
		}
		if err := s.store.Gorm().WithContext(ctx).Save(&rule).Error; err != nil {
			return err
		}
	case "disable":
		if err := s.store.Gorm().WithContext(ctx).Model(&model.Rule{}).
			Where("id = ?", p.RuleID).Updates(map[string]any{"enabled": 0, "updated_at": store.NowMS()}).Error; err != nil {
			return err
		}
	case "modify":
		var a ruleAfterModify
		if err := json.Unmarshal([]byte(p.After), &a); err != nil || a.Score < 1 || a.Score > 100 {
			return fmt.Errorf("解析降分建议失败")
		}
		if err := s.store.Gorm().WithContext(ctx).Model(&model.Rule{}).
			Where("id = ?", p.RuleID).Updates(map[string]any{"score": a.Score, "updated_at": store.NowMS()}).Error; err != nil {
			return err
		}
	default:
		return fmt.Errorf("暂不支持的建议类型: %s", p.Type)
	}
	if err := s.rt.Reload(ctx); err != nil {
		return fmt.Errorf("规则热加载失败（已保留旧规则）: %w", err)
	}
	observeH := s.rt.SettingInt(KeyRuleObserveH, 72)
	now := store.NowMS()
	status := "observing"
	observeUntil := now + int64(observeH)*3600*1000
	if mode == "inherit" {
		status = "promoted"
		observeUntil = 0
	}
	return s.store.Gorm().WithContext(ctx).Model(&model.AIRuleProposal{}).Where("id = ?", id).
		Updates(map[string]any{
			"status": status, "reviewed_by": reviewer, "applied_at": now,
			"observe_until": observeUntil, "updated_at": now,
		}).Error
}

// PromoteProposal 观察期通过（或人工提前）：mode=inherit 正式生效。
func (s *Service) PromoteProposal(ctx context.Context, id int64, reviewer string) error {
	var p model.AIRuleProposal
	if err := s.store.Gorm().WithContext(ctx).First(&p, id).Error; err != nil {
		return err
	}
	if p.Status != "observing" {
		return fmt.Errorf("建议状态 %s 不允许晋级", p.Status)
	}
	if p.Type != "add" {
		return fmt.Errorf("仅新增规则建议支持晋级（disable/modify 应用即生效）")
	}
	if err := s.store.Gorm().WithContext(ctx).Model(&model.Rule{}).
		Where("id = ? AND source = ?", p.RuleID, "ai").Update("mode", "inherit").Error; err != nil {
		return err
	}
	if err := s.rt.Reload(ctx); err != nil {
		return err
	}
	return s.store.Gorm().WithContext(ctx).Model(&model.AIRuleProposal{}).Where("id = ?", id).
		Updates(map[string]any{"status": "promoted", "reviewed_by": reviewer,
			"observe_until": 0, "updated_at": store.NowMS()}).Error
}

// RejectProposal 拒绝待审批建议。
func (s *Service) RejectProposal(ctx context.Context, id int64, reviewer string) error {
	var p model.AIRuleProposal
	if err := s.store.Gorm().WithContext(ctx).First(&p, id).Error; err != nil {
		return err
	}
	if p.Status != "pending" {
		return fmt.Errorf("建议状态 %s 不允许拒绝", p.Status)
	}
	return s.store.Gorm().WithContext(ctx).Model(&model.AIRuleProposal{}).Where("id = ?", id).
		Updates(map[string]any{"status": "rejected", "reviewed_by": reviewer, "updated_at": store.NowMS()}).Error
}

// RollbackProposal 回滚：删除已插入的 AI 规则并热加载。
func (s *Service) RollbackProposal(ctx context.Context, id int64, reviewer string) error {
	var p model.AIRuleProposal
	if err := s.store.Gorm().WithContext(ctx).First(&p, id).Error; err != nil {
		return err
	}
	switch p.Status {
	case "applied", "observing", "promoted":
	default:
		return fmt.Errorf("建议状态 %s 不允许回滚", p.Status)
	}
	switch p.Type {
	case "add":
		res := s.store.Gorm().WithContext(ctx).
			Where("id = ? AND source = ? AND builtin = 0", p.RuleID, "ai").
			Delete(&model.Rule{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			if err := s.rt.Reload(ctx); err != nil {
				return err
			}
		}
	case "disable":
		// 恢复 before.enabled
		var b ruleBefore
		_ = json.Unmarshal([]byte(p.Before), &b)
		enabled := b.Enabled
		if enabled == 0 {
			enabled = 1
		}
		if err := s.store.Gorm().WithContext(ctx).Model(&model.Rule{}).
			Where("id = ?", p.RuleID).Updates(map[string]any{"enabled": enabled, "updated_at": store.NowMS()}).Error; err != nil {
			return err
		}
		if err := s.rt.Reload(ctx); err != nil {
			return err
		}
	case "modify":
		// 恢复 before.score
		var b ruleBefore
		_ = json.Unmarshal([]byte(p.Before), &b)
		if b.Score < 1 || b.Score > 100 {
			return fmt.Errorf("回滚快照缺少合法 score")
		}
		if err := s.store.Gorm().WithContext(ctx).Model(&model.Rule{}).
			Where("id = ?", p.RuleID).Updates(map[string]any{"score": b.Score, "updated_at": store.NowMS()}).Error; err != nil {
			return err
		}
		if err := s.rt.Reload(ctx); err != nil {
			return err
		}
	default:
		return fmt.Errorf("暂不支持的建议类型回滚: %s", p.Type)
	}
	return s.store.Gorm().WithContext(ctx).Model(&model.AIRuleProposal{}).Where("id = ?", id).
		Updates(map[string]any{"status": "rolled_back", "reviewed_by": reviewer, "updated_at": store.NowMS()}).Error
}

// reviewProposal 单条观察期审查：窗口内命中过且无关联误报 → 晋级；否则回滚。
func (s *Service) reviewProposal(ctx context.Context, p *model.AIRuleProposal) {
	var hits int64
	_ = s.store.Gorm().WithContext(ctx).Model(&model.Event{}).
		Where("rule_ids LIKE ? AND ts >= ?", "%\""+p.RuleID+"\"%", p.AppliedAt).
		Count(&hits).Error
	var fps int64
	_ = s.store.Gorm().WithContext(ctx).Model(&model.AIAssessment{}).
		Where("status = ? AND (id = ? OR proposed_rule LIKE ?)", "false_positive", p.AssessmentID, "%"+p.RuleID+"%").
		Count(&fps).Error
	if hits > 0 && fps == 0 {
		_ = s.PromoteProposal(ctx, p.ID, "system:ai-review")
		return
	}
	_ = s.RollbackProposal(ctx, p.ID, "system:ai-review")
}

// ===== 六维度分析器（P2 扩展）：零命中停用 + 高噪降分 =====

// ruleBefore 建议的目标规则快照（回滚依据）。
type ruleBefore struct {
	Score   int `json:"score"`
	Enabled int `json:"enabled"`
}

// ruleAfterModify 降分建议载荷。
type ruleAfterModify struct {
	Score  int    `json:"score"`
	Reason string `json:"reason"`
}

// ruleAfterDisable 停用建议载荷。
type ruleAfterDisable struct {
	Reason string `json:"reason"`
}

// analyzeLimit 单次分析最多产出的建议数（与方案硬边界一致）。
const analyzeLimit = 10

// AnalyzeRules 扫描规则表与近 7 天事件，产出停用/降分建议：
//   - 零命中：启用中、hits=0 且从未命中（last_hit_at=0）→ disable
//   - 高噪：近 7 天 challenge+log 占比 ≥80% 且样本 ≥10 → modify 降分（至少 20）
//
// 已有 pending/observing/applied 同目标建议的规则跳过；单次上限 10 条。
func (s *Service) AnalyzeRules(ctx context.Context, by string) ([]model.AIRuleProposal, error) {
	now := store.NowMS()
	// 已有建议的目标规则集合
	var exist []model.AIRuleProposal
	if err := s.store.Gorm().WithContext(ctx).
		Where("status IN (?)", []string{"pending", "observing", "applied"}).
		Find(&exist).Error; err != nil {
		return nil, err
	}
	claimed := map[string]bool{}
	for _, p := range exist {
		claimed[p.RuleID] = true
	}

	out := make([]model.AIRuleProposal, 0, analyzeLimit)
	propose := func(row model.AIRuleProposal) {
		if len(out) >= analyzeLimit || claimed[row.RuleID] {
			return
		}
		claimed[row.RuleID] = true
		if err := s.store.Gorm().WithContext(ctx).Create(&row).Error; err == nil {
			out = append(out, row)
		}
	}

	// 维度 1：零命中
	var zeroHits []model.Rule
	if err := s.store.Gorm().WithContext(ctx).
		Where("enabled = 1 AND hits = 0 AND last_hit_at = 0").
		Order("priority, id").Limit(50).Find(&zeroHits).Error; err != nil {
		return nil, err
	}
	for _, r := range zeroHits {
		if len(out) >= analyzeLimit {
			break
		}
		b, _ := json.Marshal(ruleBefore{Score: r.Score, Enabled: r.Enabled})
		a, _ := json.Marshal(ruleAfterDisable{Reason: "零命中：启用以来从未命中，建议停用观察"})
		propose(model.AIRuleProposal{
			Type: "disable", RuleID: r.ID, Before: string(b), After: string(a),
			Rationale: "规则 " + r.Name + " 启用期间零命中（hits=0），维护成本高于收益。",
			Status:    "pending", CreatedBy: by, CreatedAt: now, UpdatedAt: now,
		})
	}

	// 维度 2：高噪（近 7 天 challenge+log 占比 ≥80% 且样本 ≥10）
	var evs []model.Event
	if err := s.store.Gorm().WithContext(ctx).
		Where("ts >= ? AND action IN (?)", now-7*24*3600*1000, []string{"challenge", "log", "block"}).
		Select("action, rule_ids").Limit(5000).Find(&evs).Error; err != nil {
		return out, nil // 事件查询失败不阻塞零命中建议
	}
	type stat struct{ soft, block int }
	stats := map[string]*stat{}
	for _, e := range evs {
		for _, id := range model.ParseStrings(e.RuleIDs) {
			st, ok := stats[id]
			if !ok {
				st = &stat{}
				stats[id] = st
			}
			if e.Action == "block" {
				st.block++
			} else {
				st.soft++
			}
		}
	}
	if len(out) < analyzeLimit && len(stats) > 0 {
		var noisy []model.Rule
		ids := make([]string, 0, len(stats))
		for id := range stats {
			ids = append(ids, id)
		}
		if err := s.store.Gorm().WithContext(ctx).Where("id IN (?)", ids).
			Order("hits DESC").Limit(50).Find(&noisy).Error; err != nil {
			return out, nil
		}
		for _, r := range noisy {
			if len(out) >= analyzeLimit {
				break
			}
			st2 := stats[r.ID]
			if st2 == nil {
				continue
			}
			total := st2.soft + st2.block
			if total < 10 || float64(st2.soft)/float64(total) < 0.8 {
				continue
			}
			newScore := r.Score / 2
			if newScore < 20 {
				newScore = 20
			}
			if newScore >= r.Score {
				continue
			}
			b, _ := json.Marshal(ruleBefore{Score: r.Score, Enabled: r.Enabled})
			a, _ := json.Marshal(ruleAfterModify{Score: newScore, Reason: "高噪：软处置占比过高，建议降分"})
			propose(model.AIRuleProposal{
				Type: "modify", RuleID: r.ID, Before: string(b), After: string(a),
				Rationale: fmt.Sprintf("规则 %s 近 7 天 %d 次命中中 %d 次（%d%%）仅挑战/记录，建议降分 %d→%d。",
					r.Name, total, st2.soft, st2.soft*100/total, r.Score, newScore),
				Status: "pending", CreatedBy: by, CreatedAt: now, UpdatedAt: now,
			})
		}
	}
	return out, nil
}

// mustJSON 序列化为 JSON 字符串（失败返回空数组，保 keywords 列合法）。
func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}
