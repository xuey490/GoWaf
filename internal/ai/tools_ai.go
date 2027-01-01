package ai

import (
	"context"
	"encoding/json"
	"fmt"

	"gowaf/internal/store/model"
	"gowaf/internal/waftools"
)

// registerAITools 把 AI 能力注册为工具（供助手对话与 stdio MCP 共用）。
// 风险分级：评估只读；生成建议 medium（落待审批）；应用/晋级/回滚 high。
func registerAITools(s *Service) {
	RegisterAIToolsOnce(s)
}

var aiToolsOnce registerOnce

type registerOnce struct {
	done map[*Service]bool
}

// RegisterAIToolsOnce 幂等注册（重复 New 不会累积）。
func RegisterAIToolsOnce(s *Service) {
	if s == nil {
		return
	}
	RegisterAIEval(s)
	RegisterAIAutoContain(s)
	RegisterAIRuleOpt(s)
	RegisterAIRuleAnalyze(s)
}

// RegisterAIAutoContain 注册自动接管封禁工具：先评估、达门槛才临时封禁，
// 未达门槛返回 skipped 与原因；永久/全局封禁仍走 waf_ban_ip（需人工确认）。
func RegisterAIAutoContain(s *Service) {
	waftools.Register(waftools.Def{
		Name: "ai_auto_contain", Risk: waftools.RiskMedium, Perm: "ip:ban",
		Description: "自动接管处置：对指定事件（eventId）或 IP 的最近可疑事件先做 AI 评估，达到门槛时自动临时封禁来源 IP。" +
			"门槛：结论 malicious、置信度 ≥ ai.auto_block.min_confidence（默认 0.6）、评估证据非空、误报风险非 high、" +
			"攻击类别在白名单、未命中白名单/内网/控制台管理 IP/近期误报，且自动接管开关开启、紧急停止关闭。" +
			"封禁始终为临时封禁（TTL 受自主等级上限约束，最长 24h，作用域为事件站点）；不满足时返回 action=skipped 与 reason。" +
			"需要永久封禁、全局封禁等需人工确认的动作时仍使用 waf_ban_ip。",
		InputSchema: `{"type":"object","properties":{"eventId":{"type":"integer","description":"事件 ID（与 ip 二选一）"},"ip":{"type":"string","description":"来源 IP（与 eventId 二选一）"},"site":{"type":"string","description":"站点（可选）"}}}`,
		Handler: func(ctx context.Context, env *waftools.Env, args json.RawMessage) (json.RawMessage, error) {
			var in AutoContainInput
			if err := json.Unmarshal(args, &in); err != nil {
				return nil, fmt.Errorf("参数格式错误: %w", err)
			}
			in.Source = "ai-tool"
			res, err := s.AutoContain(ctx, in)
			if err != nil {
				return nil, err
			}
			return json.Marshal(res)
		},
	})
}

// RegisterAIEval 注册评估类工具。
func RegisterAIEval(s *Service) {
	waftools.Register(waftools.Def{
		Name: "ai_assess_event", Risk: waftools.RiskLow, Perm: "ai:operate",
		Description: "对指定事件发起 AI 评估（收集同 IP 行为序列与画像后输出结论/置信度/建议），返回评估记录。",
		InputSchema: `{"type":"object","required":["eventId"],"properties":{"eventId":{"type":"integer"}}}`,
		Handler: func(ctx context.Context, env *waftools.Env, args json.RawMessage) (json.RawMessage, error) {
			var in struct {
				EventID uint `json:"eventId"`
			}
			if err := json.Unmarshal(args, &in); err != nil || in.EventID == 0 {
				return nil, fmt.Errorf("缺少参数 eventId")
			}
			var ev model.Event
			if err := s.store.Gorm().WithContext(ctx).First(&ev, in.EventID).Error; err != nil {
				return nil, fmt.Errorf("事件不存在: %d", in.EventID)
			}
			row, err := s.AssessEvent(ctx, ev, "manual")
			if err != nil {
				return nil, err
			}
			if row == nil {
				return json.RawMessage(`{"skipped":"10 分钟内已评估过同 IP 同路径"}`), nil
			}
			return json.Marshal(row)
		},
	})
}

// RegisterAIRuleOpt 注册规则建议类工具。
func RegisterAIRuleOpt(s *Service) {
	waftools.Register(waftools.Def{
		Name: "ai_rule_propose", Risk: waftools.RiskMedium, Perm: "ai:operate",
		Description: "基于已有评估生成新检测规则建议（自动做 RE2/keywords/良性样本校验），落为待审批建议并返回。需要评估已给出 proposed_rule。",
		InputSchema: `{"type":"object","required":["assessmentId"],"properties":{"assessmentId":{"type":"integer"}}}`,
		Handler: func(ctx context.Context, env *waftools.Env, args json.RawMessage) (json.RawMessage, error) {
			var in struct {
				AssessmentID int64 `json:"assessmentId"`
			}
			if err := json.Unmarshal(args, &in); err != nil || in.AssessmentID <= 0 {
				return nil, fmt.Errorf("缺少参数 assessmentId")
			}
			row, err := s.ProposeFromAssessment(ctx, in.AssessmentID, "ai-tool")
			if err != nil {
				return nil, err
			}
			return json.Marshal(row)
		},
	})
	waftools.Register(waftools.Def{
		Name: "ai_proposal_apply", Risk: waftools.RiskHigh, Perm: "rule:write",
		Description: "应用一条待审批规则建议：插入规则（观察模式 log）并热加载，进入观察期。",
		InputSchema: `{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}}}`,
		Handler:     proposalAction(s, "apply"),
	})
	waftools.Register(waftools.Def{
		Name: "ai_proposal_promote", Risk: waftools.RiskHigh, Perm: "rule:write",
		Description: "把观察中的规则建议晋级为正式生效（mode=inherit）。",
		InputSchema: `{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}}}`,
		Handler:     proposalAction(s, "promote"),
	})
	waftools.Register(waftools.Def{
		Name: "ai_proposal_rollback", Risk: waftools.RiskHigh, Perm: "rule:write",
		Description: "回滚一条已应用的建议：删除对应 AI 规则并热加载。",
		InputSchema: `{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}}}`,
		Handler:     proposalAction(s, "rollback"),
	})
	waftools.Register(waftools.Def{
		Name: "ai_proposal_reject", Risk: waftools.RiskMedium, Perm: "rule:write",
		Description: "拒绝一条待审批建议。",
		InputSchema: `{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}}}`,
		Handler:     proposalAction(s, "reject"),
	})
}

// proposalAction 生成建议状态变更的统一 handler。
func proposalAction(s *Service, action string) func(ctx context.Context, env *waftools.Env, args json.RawMessage) (json.RawMessage, error) {
	return func(ctx context.Context, env *waftools.Env, args json.RawMessage) (json.RawMessage, error) {
		var in struct {
			ID int64 `json:"id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.ID <= 0 {
			return nil, fmt.Errorf("缺少参数 id")
		}
		var err error
		switch action {
		case "apply":
			err = s.ApplyProposal(ctx, in.ID, "ai-tool")
		case "promote":
			err = s.PromoteProposal(ctx, in.ID, "ai-tool")
		case "rollback":
			err = s.RollbackProposal(ctx, in.ID, "ai-tool")
		case "reject":
			err = s.RejectProposal(ctx, in.ID, "ai-tool")
		}
		if err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
}

// RegisterAIRuleAnalyze 注册规则体检工具（medium：生成待审批建议）。
func RegisterAIRuleAnalyze(s *Service) {
	waftools.Register(waftools.Def{
		Name: "ai_rule_analyze", Risk: waftools.RiskMedium, Perm: "ai:operate",
		Description: "规则体检：扫描零命中与高噪规则，自动产出停用/降分建议（待审批），返回生成数量与明细。",
		InputSchema: `{"type":"object","properties":{}}`,
		Handler: func(ctx context.Context, env *waftools.Env, args json.RawMessage) (json.RawMessage, error) {
			rows, err := s.AnalyzeRules(ctx, "ai-tool")
			if err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"created": len(rows), "proposals": rows})
		},
	})
}
