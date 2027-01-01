package plugin

import (
	"sort"
	"strings"

	"gowaf/internal/store"
	"gowaf/internal/store/model"
	"gowaf/plugins"
)

// exampleMeta 示例插件的默认元数据（权限/主机白名单/说明）。
var exampleMeta = map[string]struct {
	desc  string
	perms string
	hosts string
}{
	"auto-ban-scanner": {"同一 IP 10 分钟内 5 次高危拦截 → 封禁 1 小时", "log,ban", ""},
	"brute-force":      {"登录路径 60 秒内 10 次 401/403 → 封禁 30 分钟", "log,ban", ""},
	"geo-block":        {"指定国家代码请求直接封禁（示例清单：KP）", "log,ban", ""},
	"notify-webhook":   {"高危拦截外发 JSON Webhook（需配置 http_hosts）", "log,http", "hooks.example.com"},
	"rate-anomaly":     {"单 IP 每分钟事件数超过 300 → 封禁 10 分钟", "log,ban", ""},
}

// SeedExamples 首次启动且 plugins 表为空时，把内嵌示例脚本以「禁用」状态写入数据库。
// 返回 error：数据库读写错误；已存在任何插件时直接返回 nil（不覆盖用户数据）。
func SeedExamples(st *store.Store) error {
	if st == nil {
		return nil
	}
	var n int64
	if err := st.Gorm().Model(&model.Plugin{}).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	entries, err := plugins.FS.ReadDir(".")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".lua") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	now := store.NowMS()
	for _, fn := range names {
		b, err := plugins.FS.ReadFile(fn)
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(fn, ".lua")
		meta := exampleMeta[name]
		row := model.Plugin{
			Name:        name,
			Description: meta.desc,
			Script:      string(b),
			Enabled:     0,
			Permissions: meta.perms,
			HTTPHosts:   meta.hosts,
			TimeoutMS:   DefaultTimeoutMS,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := st.Gorm().Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}
