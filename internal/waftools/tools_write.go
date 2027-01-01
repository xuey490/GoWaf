package waftools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gowaf/internal/guard"
	"gowaf/internal/metrics"
	"gowaf/internal/store/model"
)

// registerWriteTools 注册写类工具（medium/high/critical）。
func registerWriteTools() {
	Register(Def{
		Name: "waf_ban_ip", Risk: RiskMedium, Perm: "ip:ban",
		Description: "封禁一个来源 IP：ttl（秒，0=永久）与 reason 必给，scope 为 global/site。永久封禁或全局封禁属于高危动作。",
		InputSchema: `{"type":"object","required":["ip","reason"],"properties":{"ip":{"type":"string"},"reason":{"type":"string","description":"封禁原因，必须写明依据"},"ttl":{"type":"integer","description":"秒，0=永久"},"scope":{"type":"string","description":"global/site，缺省 site 时需给 site"},"site":{"type":"string"}}}`,
		Handler:     handleBanIP,
	})
	Register(Def{
		Name: "waf_unban_ip", Risk: RiskMedium, Perm: "ip:ban",
		Description: "按封禁记录 ID 解除封禁并重置该 IP 的自动封禁连击计数。",
		InputSchema: `{"type":"object","required":["id"],"properties":{"id":{"type":"integer"}}}`,
		Handler:     handleUnbanIP,
	})
	Register(Def{
		Name: "waf_settings_update", Risk: RiskCritical, Perm: "settings:write",
		Description: "修改 WAF 设置（阈值/模式/开关等）。属于改变安全基线的极高危动作，任何自主等级都不允许自动执行，只能引导用户到设置页操作。",
		InputSchema: `{"type":"object","properties":{"key":{"type":"string"},"value":{"type":"string"}}}`,
		Handler:     handleSettingsUpdate,
	})
}

// handleBanIP 封禁 IP：白名单优先（直接拒绝），落 bans 表并同步内存封禁表。
func handleBanIP(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		IP     string `json:"ip"`
		Reason string `json:"reason"`
		TTL    int64  `json:"ttl"`
		Scope  string `json:"scope"`
		Site   string `json:"site"`
	}
	if err := argsOf(args, &in); err != nil {
		return nil, err
	}
	in.IP = strings.TrimSpace(in.IP)
	if in.IP == "" {
		return nil, fmt.Errorf("缺少参数 ip")
	}
	if strings.TrimSpace(in.Reason) == "" {
		return nil, fmt.Errorf("缺少参数 reason：封禁必须写明依据")
	}
	addr, ok := guard.ParseIP(in.IP)
	if !ok {
		return nil, fmt.Errorf("非法 IP: %s", in.IP)
	}
	scope, site := in.Scope, in.Site
	if scope == "" {
		if site != "" {
			scope = "site"
		} else {
			scope = "global"
		}
	}
	if scope == "site" && site == "" {
		return nil, fmt.Errorf("scope=site 时必须提供 site")
	}
	if scope == "site" {
		siteOnly := site
		if env.RT.IPList().IsWhitelisted(addr, siteOnly) {
			return nil, fmt.Errorf("该 IP 在站点白名单中，白名单优先于封禁")
		}
	} else {
		site = ""
		if env.RT.IPList().IsWhitelistedAnywhere(addr) {
			return nil, fmt.Errorf("该 IP 在白名单中，白名单优先于封禁")
		}
	}
	now := nowFunc()
	expires := int64(0)
	if in.TTL > 0 {
		expires = now + in.TTL*1000
	}
	row := model.Ban{
		IP: in.IP, Reason: in.Reason, Source: "ai", Scope: scope, Site: site,
		HitCount: 1, CreatedAt: now, ExpiresAt: expires,
	}
	if err := env.Store.Gorm().WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	env.RT.Bans.Ban(in.IP, site, expires)
	metrics.BannedGauge.Set(float64(env.RT.Bans.Size()))
	return mustJSON(map[string]any{
		"ok": true, "id": row.ID, "ip": in.IP, "scope": scope, "site": site,
		"expiresAt": expires, "permanent": in.TTL <= 0,
	}), nil
}

// handleUnbanIP 解除封禁：释放记录、同步内存表并重置自动封禁连击。
func handleUnbanIP(ctx context.Context, env *Env, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		ID uint `json:"id"`
	}
	if err := argsOf(args, &in); err != nil || in.ID == 0 {
		return nil, fmt.Errorf("缺少参数 id")
	}
	var row model.Ban
	if err := env.Store.Gorm().WithContext(ctx).First(&row, in.ID).Error; err != nil {
		return nil, fmt.Errorf("封禁记录不存在: %d", in.ID)
	}
	if err := env.Store.Gorm().WithContext(ctx).Model(&model.Ban{}).Where("id = ?", in.ID).
		Update("released_at", nowFunc()).Error; err != nil {
		return nil, err
	}
	site := ""
	if row.Scope == "site" {
		site = row.Site
	}
	env.RT.Bans.Unban(row.IP, site)
	if row.Scope != "site" {
		if err := env.Store.Gorm().WithContext(ctx).Model(&model.Ban{}).
			Where("ip = ? AND source = ? AND released_at = 0", row.IP, "auto").
			Update("released_at", nowFunc()).Error; err != nil {
			return nil, err
		}
		env.RT.Hits.Reset(row.IP)
	}
	metrics.BannedGauge.Set(float64(env.RT.Bans.Size()))
	return mustJSON(map[string]any{"ok": true, "id": in.ID, "ip": row.IP}), nil
}

// handleSettingsUpdate critical 工具：永不自动执行（门禁层在任何自主等级都
// 会拦截 critical），该 handler 只会在人工经由 API Token 直调 stdio 传输时
// 被触达，这里同样要求走控制台设置页，避免绕过校验与回滚机制。
func handleSettingsUpdate(_ context.Context, _ *Env, _ json.RawMessage) (json.RawMessage, error) {
	return nil, fmt.Errorf("修改设置请在控制台设置页操作：该动作属于安全基线变更，AI 仅能给出建议")
}

// NowFuncForTest 暴露时间源替换（仅测试使用）。
func NowFuncForTest(f func() int64) { nowFunc = f }

var _ = time.Now
