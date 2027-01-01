// Package model 定义 WAF 的全部 GORM 数据模型。
//
// 覆盖管理员账号（User）、刷新令牌（RefreshToken）、站点（Site）、检测规则（Rule）、
// 规则例外（RuleException）、威胁情报源（IntelSource）、IP 黑白名单（IPRule）、
// 封禁（Ban）、计划任务（Task）、请求事件（Event）、分钟聚合（Stats1m）、
// 审计日志（AuditLog）、键值配置（Setting）、配置快照（ConfigVersion）、
// 通知记录（NotifyLog）、SecLang 规则包（SeclangPackage）等表结构。
//
// 约定：
//  1. 时间一律存 Unix 毫秒（int64），不用 time.Time，避免 SQLite 时区与格式歧义；
//  2. JSON 数组字段用 string 存，读写时由 service 层负责序列化；
//  3. 只有"配置类表"走 GORM；events / stats_1m 见 store 包的原生 SQL 实现。
package model

import (
	"encoding/json"
	"fmt"
	"strings"
)

// TableName 指定 User 模型对应的数据库表名。
// 参数：无；返回：表名 "sys_users"。
func (User) TableName() string { return "sys_users" }

// User 管理员账号表。
type User struct {
	ID           uint   `gorm:"primaryKey;autoIncrement" json:"userId"`                        // 主键，自增；JSON 输出为 userId
	UserName     string `gorm:"column:user_name;uniqueIndex;size:64;not null" json:"userName"` // 登录名，列 user_name，唯一索引，最长 64 字符
	PasswordHash string `gorm:"column:password_hash;size:128;not null" json:"-"`               // 密码哈希（bcrypt），不出现在 JSON 中
	NickName     string `gorm:"column:nick_name;size:64" json:"nickName"`                      // 显示昵称
	Email        string `gorm:"column:email;size:128" json:"email"`                            // 邮箱
	Avatar       string `gorm:"column:avatar;size:255" json:"avatar"`                          // 头像地址
	Role         string `gorm:"column:role;size:32;not null;default:admin" json:"role"`        // 角色标识（旧字段，兼容保留；生效角色见 RoleID）
	Buttons      string `gorm:"column:buttons;size:512" json:"-"`                              // 按钮级权限标识集合（JSON 数组，直授权限，与角色权限取并集），不出现在 JSON 中
	RoleID       uint   `gorm:"column:role_id;not null;default:0" json:"roleId"`               // 绑定的角色 ID（sys_roles.id）；0 = 未绑定，按 viewer 兜底
	Status       int    `gorm:"column:status;not null;default:1" json:"status"`                // 账号状态：1 启用（可登录），非 1 拒绝登录；默认 1
	// TOTP 两步验证（RFC 6238）：secret 为 Base32 密钥；enabled=1 时登录必须附验证码。
	// secret 不出 JSON（敏感）；enabled 不带 default tag，保证关闭时零值能落库。
	TOTPSecret  string `gorm:"column:totp_secret;size:64;not null;default:''" json:"-"`
	TOTPEnabled int    `gorm:"column:totp_enabled;not null" json:"-"`
	LastLoginAt int64  `gorm:"column:last_login_at" json:"lastLoginAt"`         // 上次登录时间（Unix 毫秒）
	LastLoginIP string `gorm:"column:last_login_ip;size:64" json:"lastLoginIp"` // 上次登录 IP
	CreatedAt   int64  `gorm:"column:created_at" json:"createdAt"`              // 创建时间（Unix 毫秒）
	UpdatedAt   int64  `gorm:"column:updated_at" json:"updatedAt"`              // 更新时间（Unix 毫秒）
	DeletedAt   int64  `gorm:"column:deleted_at;index" json:"-"`                // 软删除标记（0=未删除），带索引；不出现在 JSON 中
}

// TableName 指定 RefreshToken 模型对应的数据库表名。
// 参数：无；返回：表名 "sys_refresh_tokens"。
func (RefreshToken) TableName() string { return "sys_refresh_tokens" }

// RefreshToken 可吊销的刷新令牌表。
type RefreshToken struct {
	ID        uint   `gorm:"primaryKey;autoIncrement" json:"id"`                 // 主键，自增
	UserID    uint   `gorm:"column:user_id;index" json:"userId"`                 // 所属用户 ID，带索引
	JTI       string `gorm:"column:jti;uniqueIndex;size:64;not null" json:"jti"` // JWT ID，令牌唯一标识，唯一索引，吊销时按它匹配
	ExpiresAt int64  `gorm:"column:expires_at;not null" json:"expiresAt"`        // 过期时间（Unix 毫秒）
	RevokedAt int64  `gorm:"column:revoked_at" json:"revokedAt"`                 // 吊销时间（0=未吊销）
	ClientIP  string `gorm:"column:client_ip;size:64" json:"clientIp"`           // 签发时的客户端 IP
	UserAgent string `gorm:"column:user_agent;size:255" json:"userAgent"`        // 签发时的 User-Agent
	CreatedAt int64  `gorm:"column:created_at" json:"createdAt"`                 // 签发时间（Unix 毫秒）
}

// NormalizeBehindCDN 把各种写法收敛成两种取值：” 或 'cloudflare'。
//
// 只认 cloudflare：取真实 IP 依赖 trusted_proxies 里的具体网段，
// 随便填一个 CDN 名字不会带来任何行为，只会制造「以为配好了」的错觉。
// 放在 model 包里是为了让控制台接口与 YAML 种子数据共用同一套规则。
// 参数 v：用户输入的 CDN 名称（可含首尾空白、大小写任意）。
// 返回：输入等价于 "cloudflare" 时返回 "cloudflare"，否则返回 ”（直连）。
func NormalizeBehindCDN(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), "cloudflare") {
		return "cloudflare"
	}
	return ""
}

// TableName 指定 Site 模型对应的数据库表名。
// 参数：无；返回：表名 "sites"。
func (Site) TableName() string { return "sites" }

// Site 站点表（Host → 上游的转发配置）。
type Site struct {
	ID            uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                // 主键，自增
	Name          string `gorm:"column:name;size:64;not null" json:"name"`                          // 站点名称，最长 64 字符
	Hosts         string `gorm:"column:hosts;size:512;not null" json:"-"`                           // 匹配的 Host 列表（JSON 数组），不出现在 JSON 中
	Upstream      string `gorm:"column:upstream;size:255;not null" json:"upstream"`                 // 上游目标地址
	Enabled       int    `gorm:"column:enabled;not null;default:1" json:"enabled"`                  // 是否启用：1 启用 / 0 停用，默认 1
	DetectBody    int    `gorm:"column:detect_body;not null;default:1" json:"detectBody"`           // 是否检测请求体：1 检测 / 0 跳过，默认 1
	MaxBodyBytes  int    `gorm:"column:max_body_bytes;not null;default:262144" json:"maxBodyBytes"` // body 检测上限（字节），默认 256KB，超过则不读不检
	WhitelistPath string `gorm:"column:whitelist_paths;size:1024" json:"-"`                         // 免检测路径白名单（JSON 数组，支持 * 前缀通配），不出现在 JSON 中
	RateLimit     string `gorm:"column:rate_limit;size:255" json:"-"`                               // 站点级限流配置（JSON 对象），不出现在 JSON 中
	// BehindCDN 标记站点是否在 CDN 回源之后：'' 直连 ｜ 'cloudflare'。
	// 不带 default tag：GORM 对「有 default 且值为零」的字段会省略该列，
	// 导致把 cloudflare 改回直连时写不进去（同 Rule.Builtin 的坑）。
	BehindCDN string `gorm:"column:behind_cdn;size:32;not null" json:"behindCdn"` // 是否在 CDN 之后：'' 直连 / 'cloudflare'；无 default 以保证零值能落库
	// ProtectCfg 站点级防护覆盖配置：'' 跟随全局；否则 JSON（SiteProtect）。
	// 同样不带 default tag，理由同上——把自定义改回"跟随全局"时零值必须能落库。
	ProtectCfg string `gorm:"column:protect_cfg;size:1024;not null" json:"-"` // 防护覆盖配置：'' 跟随全局 / JSON（SiteProtect）；不出现在 JSON 中
	// BlockPage 自定义拦截页：'' 使用内置模板；否则 JSON（BlockPage）。
	BlockPage string `gorm:"column:block_page;size:4096;not null;default:''" json:"-"` // 自定义拦截页配置：'' 内置模板 / JSON（BlockPage）；不出现在 JSON 中
	CreatedAt int64  `gorm:"column:created_at" json:"createdAt"`                       // 创建时间（Unix 毫秒）
	UpdatedAt int64  `gorm:"column:updated_at" json:"updatedAt"`                       // 更新时间（Unix 毫秒）
}

// BlockPage 站点级自定义拦截页配置（以 JSON 形式存于 Site.BlockPage 列）。
//
// HTML 是完整模板文本，支持占位符：{{status}} 状态码、{{reason}} 拦截原因、
// {{reqid}} 请求 ID、{{site}} 站点名。占位符在渲染时做 HTML 转义（模板本身
// 为管理员受控内容，占位值一律转义防二次注入）。
type BlockPage struct {
	Enabled int    `json:"enabled"` // 1 启用自定义模板 / 0 使用内置模板
	HTML    string `json:"html"`    // 拦截页 HTML 模板
}

// ParseBlockPage 解析并校验 block_page 列。
// 参数 raw：库中存储的原始字符串（” 或 "null" 视为使用内置模板）。
// 返回：使用内置模板时 (nil, nil)；配置合法时返回解析结果；JSON 非法返回错误。
func ParseBlockPage(raw string) (*BlockPage, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, nil
	}
	var p BlockPage
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, fmt.Errorf("block_page JSON 非法: %w", err)
	}
	if p.HTML != "" && len(p.HTML) > 4096 {
		return nil, fmt.Errorf("拦截页模板过长（上限 4096 字节）")
	}
	if p.Enabled == 1 && strings.TrimSpace(p.HTML) == "" {
		return nil, fmt.Errorf("启用自定义拦截页时模板不能为空")
	}
	return &p, nil
}

// SiteProtect 站点级防护覆盖配置（以 JSON 形式存于 Site.ProtectCfg 列）。
//
// 语义：Enabled=1 时启用站点自定义；每个字段 0/"" 表示该维度跟随全局，
// 非 0 表示覆盖。启用后限流计数独立于全局（桶按"站点+IP"隔离），
// 避免十几个站点共享一个计数器把单 IP 指标挤爆。
type SiteProtect struct {
	Enabled        int    `json:"enabled"`                  // 1 启用站点自定义防护 / 0 关闭（跟随全局）
	Mode           string `json:"mode,omitempty"`           // 工作模式：observe 观察 / protect 拦截；空=跟随全局
	BlockScore     int    `json:"blockScore,omitempty"`     // 拦截分数线（1~1000，需大于 challengeScore）；0=跟随全局
	ChallengeScore int    `json:"challengeScore,omitempty"` // 人机挑战分数线（1~1000）；0=跟随全局
	IPRPS          int    `json:"ipRps,omitempty"`          // 单 IP 每秒请求数阈值；0=跟随全局
	IPBurst        int    `json:"ipBurst,omitempty"`        // 单 IP 突发容量阈值；0=跟随全局
	IPPerMinute    int    `json:"ipPerMinute,omitempty"`    // 单 IP 每分钟请求数阈值；0=跟随全局
}

// ParseSiteProtect 解析并校验 protect_cfg 列。
// 参数 raw：库中存储的原始字符串（” 或 "null" 视为未启用，跟随全局）。
// 返回：跟随全局时 (nil, nil)；配置合法时返回解析出的 SiteProtect；
// JSON 非法或字段校验失败时返回 (nil, error)。
func ParseSiteProtect(raw string) (*SiteProtect, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, nil
	}
	var p SiteProtect
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, fmt.Errorf("protect_cfg JSON 非法: %w", err)
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// validate 校验站点防护覆盖配置的取值合法性。
// 参数：无（校验接收者 p 的各字段）。
// 返回：nil 表示合法；否则返回描述违规原因的错误
// （enabled 只能 0/1，mode 只能 observe/protect，数值范围 0~1000000，
// blockScore/challengeScore 需在 1~1000 且 blockScore > challengeScore）。
func (p *SiteProtect) validate() error {
	if p.Enabled != 0 && p.Enabled != 1 {
		return fmt.Errorf("enabled 只能是 0 或 1")
	}
	if p.Mode != "" && p.Mode != "observe" && p.Mode != "protect" {
		return fmt.Errorf("mode 只能是 observe/protect")
	}
	for k, v := range map[string]int{
		"blockScore": p.BlockScore, "challengeScore": p.ChallengeScore,
		"ipRps": p.IPRPS, "ipBurst": p.IPBurst, "ipPerMinute": p.IPPerMinute,
	} {
		if v < 0 || v > 1000000 {
			return fmt.Errorf("%s 超出范围", k)
		}
	}
	if p.BlockScore > 0 && p.BlockScore > 1000 {
		return fmt.Errorf("blockScore 必须是 1~1000")
	}
	if p.ChallengeScore > 0 && p.ChallengeScore > 1000 {
		return fmt.Errorf("challengeScore 必须是 1~1000")
	}
	if p.BlockScore > 0 && p.ChallengeScore > 0 && p.BlockScore <= p.ChallengeScore {
		return fmt.Errorf("必须满足 blockScore > challengeScore")
	}
	return nil
}

// TableName 指定 Task 模型对应的数据库表名。
// 参数：无；返回：表名 "tasks"。
func (Task) TableName() string { return "tasks" }

// Task 计划任务表。内置任务名白名单见 internal/tasks 包的 builtinTasks。
type Task struct {
	Name           string `gorm:"column:name;primaryKey;size:32" json:"name"`                       // 任务名，主键，最长 32 字符
	Enabled        int    `gorm:"column:enabled;not null;default:1" json:"enabled"`                 // 是否启用：1 启用 / 0 停用，默认 1
	IntervalH      int    `gorm:"column:interval_h;not null;default:6" json:"intervalH"`            // 执行间隔（小时），默认 6
	Params         string `gorm:"column:params;size:255;not null" json:"-"`                         // 任务参数（JSON 对象），不出现在 JSON 中
	LastRunMs      int64  `gorm:"column:last_run_ms;not null;default:0" json:"lastRunMs"`           // 上次执行时间（Unix 毫秒，0=从未执行）
	LastResult     string `gorm:"column:last_result;size:255;not null" json:"lastResult"`           // 上次执行结果摘要（成功描述或失败原因）
	LastDurationMs int64  `gorm:"column:last_duration_ms;not null;default:0" json:"lastDurationMs"` // 上次执行耗时（毫秒）
	TotalRuns      int64  `gorm:"column:total_runs;not null;default:0" json:"totalRuns"`            // 累计执行次数
	UpdatedAt      int64  `gorm:"column:updated_at" json:"updatedAt"`                               // 配置更新时间（Unix 毫秒）
}

// TableName 指定 Rule 模型对应的数据库表名。
// 参数：无；返回：表名 "rules"。
func (Rule) TableName() string { return "rules" }

// Rule 检测规则表。
type Rule struct {
	ID       string `gorm:"column:id;primaryKey;size:64" json:"id"`                     // 规则 ID，主键，最长 64 字符
	Name     string `gorm:"column:name;size:128;not null" json:"name"`                  // 规则名称
	Category string `gorm:"column:category;size:32;not null;index" json:"category"`     // 攻击类别（如 sqli/xss），带索引
	Score    int    `gorm:"column:score;not null;default:30" json:"score"`              // 命中后累加的风险分，默认 30
	Targets  string `gorm:"column:targets;size:128;not null" json:"targets"`            // 检测目标，逗号分隔：path,query,body,header,cookie,ua
	Keywords string `gorm:"column:keywords;size:1024" json:"-"`                         // 关键字列表（JSON 数组），供 AC 自动机预筛；不出现在 JSON 中
	Pattern  string `gorm:"column:pattern;size:2048" json:"pattern"`                    // 正则表达式
	Action   string `gorm:"column:action;size:16;not null;default:block" json:"action"` // 处置动作：block/challenge/log/ban（ban: 命中即封禁来源 IP），默认 block
	Enabled  int    `gorm:"column:enabled;not null;default:1" json:"enabled"`           // 是否启用：1 启用 / 0 停用，默认 1
	// Builtin 不带 default tag：GORM 对「有 default 且值为零」的字段会省略该列，
	// 导致自建规则被写成内置规则而无法删除，这里必须让零值真正落库。
	Builtin   int    `gorm:"column:builtin;not null" json:"builtin"`               // 1 内置规则（不可删除）/ 0 用户自建；无 default 以保证零值能落库
	Priority  int    `gorm:"column:priority;not null;default:100" json:"priority"` // 执行优先级，默认 100
	Remark    string `gorm:"column:remark;size:255" json:"remark"`                 // 备注说明
	UpdatedAt int64  `gorm:"column:updated_at" json:"updatedAt"`                   // 更新时间（Unix 毫秒）

	// 规则包字段：来源 / 维护方 / 版本 / 分组，支持按来源整组启停与升级对比。
	Source  string `gorm:"column:source;size:16;not null;default:builtin" json:"source"` // 规则来源标识（内置为 builtin，自建为 custom 等），默认 builtin
	Vendor  string `gorm:"column:vendor;size:32;not null;default:gowaf" json:"vendor"`   // 维护方标识，默认 gowaf
	Version string `gorm:"column:version;size:32;not null;default:1" json:"version"`     // 规则包版本，默认 "1"
	// Group 列名避开 SQL 关键字 group。
	Group string `gorm:"column:rule_group;size:64;not null;default:base" json:"group"` // 规则分组，列名 rule_group 避开 SQL 关键字 group，默认 base
	// Mode: inherit（跟随引擎）/ log（只记录不计分）/ block
	Mode string `gorm:"column:mode;size:16;not null;default:inherit" json:"mode"` // 生效模式：inherit 跟随引擎 / log 只记录不计分 / block 拦截，默认 inherit

	// 命中统计由后台任务定期回写，用于判断规则是否还有价值。
	Hits      int64 `gorm:"column:hits;not null;default:0" json:"hits"`             // 累计命中次数（后台任务定期回写）
	LastHitAt int64 `gorm:"column:last_hit_at;not null;default:0" json:"lastHitAt"` // 最近命中时间（Unix 毫秒，0=从未命中）
}

// RuleException 规则例外表：用于误报治理。
//
// 匹配语义（全部为空 = 全站全规则生效，谨慎使用）：
//   - Site 为空表示所有站点；
//   - RuleID 为空表示该路径/参数下的所有规则都跳过；
//   - PathPrefix 按前缀匹配请求路径；
//   - Param 命中参数名（query/body 的 key）时跳过。
type RuleException struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                     // 主键，自增
	Site       string `gorm:"column:site;size:64;not null" json:"site"`               // 生效站点名，空串=所有站点
	RuleID     string `gorm:"column:rule_id;size:64;not null" json:"ruleId"`          // 例外针对的规则 ID，空串=该范围内所有规则
	Category   string `gorm:"column:category;size:32;not null" json:"category"`       // 例外针对的攻击类别，空串=所有类别
	PathPrefix string `gorm:"column:path_prefix;size:255;not null" json:"pathPrefix"` // 请求路径前缀，空串=所有路径
	Param      string `gorm:"column:param;size:64;not null" json:"param"`             // 命中即跳过的参数名（query/body 的 key），空串=不按参数过滤
	Note       string `gorm:"column:note;size:255;not null" json:"note"`              // 例外原因备注
	Enabled    int    `gorm:"column:enabled;not null;default:1" json:"enabled"`       // 是否启用：1 启用 / 0 停用，默认 1
	CreatedBy  string `gorm:"column:created_by;size:64;not null" json:"createdBy"`    // 创建人
	CreatedAt  int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`  // 创建时间（Unix 毫秒）
}

// TableName 指定 RuleException 模型对应的数据库表名。
// 参数：无；返回：表名 "rule_exceptions"。
func (RuleException) TableName() string { return "rule_exceptions" }

// IntelSource 威胁情报源表：定时拉取 IP/CIDR 列表并落进封禁表。
//
// Kind=ip 时按纯文本列表解析（每行一条，支持 # 注释）；
// Kind=json 时抓 JSON 并递归提取其中的 IP/CIDR 字段（AbuseIPDB、CrowdSec CTI 等）。
// Headers 是随请求发送的自定义头，用来放 API Key；Scope=site 时只对指定站点生效。
type IntelSource struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                        // 主键，自增
	Name       string `gorm:"column:name;size:64;not null" json:"name"`                  // 情报源名称
	URL        string `gorm:"column:url;size:512;not null" json:"url"`                   // 拉取地址
	Kind       string `gorm:"column:kind;size:16;not null;default:ip" json:"kind"`       // 数据格式：ip 纯文本列表 / json JSON 递归提取，默认 ip
	Headers    string `gorm:"column:headers;not null;default:''" json:"headers"`         // 请求自定义头（JSON 对象，可放 API Key），默认空
	Scope      string `gorm:"column:scope;size:16;not null;default:global" json:"scope"` // 生效范围：global 全局 / site 指定站点，默认 global
	Site       string `gorm:"column:site;size:64;not null" json:"site"`                  // Scope=site 时的生效站点名
	TTLSeconds int64  `gorm:"column:ttl_seconds;not null;default:0" json:"ttlSeconds"`   // 情报缓存有效期（秒），即两次拉取的最小间隔，默认 0
	Enabled    int    `gorm:"column:enabled;not null;default:1" json:"enabled"`          // 是否启用：1 启用 / 0 停用，默认 1
	LastSyncAt int64  `gorm:"column:last_sync_at;not null;default:0" json:"lastSyncAt"`  // 上次同步时间（Unix 毫秒，0=从未同步）
	LastCount  int    `gorm:"column:last_count;not null;default:0" json:"lastCount"`     // 上次同步拉取到的条目数
	LastError  string `gorm:"column:last_error;size:255;not null" json:"lastError"`      // 上次同步的错误信息（空=成功）
	CreatedAt  int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`     // 创建时间（Unix 毫秒）
}

// TableName 指定 IntelSource 模型对应的数据库表名。
// 参数：无；返回：表名 "intel_sources"。
func (IntelSource) TableName() string { return "intel_sources" }

// TableName 指定 IPRule 模型对应的数据库表名。
// 参数：无；返回：表名 "ip_rules"。
func (IPRule) TableName() string { return "ip_rules" }

// IPRule IP 黑白名单表。
//
// Scope=global 时 Site 为空、对所有站点生效；Scope=site 时只在 Site 指定站点生效。
// Site 存站点名（events.site 同样存名字，数据面直接按 Route.SiteName 比对），
// 站点改名由 SiteUpdate 级联更新。
type IPRule struct {
	ID        uint   `gorm:"primaryKey;autoIncrement" json:"id"`                        // 主键，自增
	IP        string `gorm:"column:ip;size:64;not null" json:"ip"`                      // 单个 IP 或 CIDR 网段
	Kind      string `gorm:"column:kind;size:16;not null" json:"kind"`                  // 名单类型：black 黑名单 / white 白名单
	Scope     string `gorm:"column:scope;size:64;not null;default:global" json:"scope"` // 生效范围：global 全局 / site 指定站点，默认 global
	Site      string `gorm:"column:site;size:64;not null" json:"site"`                  // Scope=site 时的生效站点名
	Reason    string `gorm:"column:reason;size:255" json:"reason"`                      // 加入名单的原因
	ExpiresAt int64  `gorm:"column:expires_at;not null;default:0" json:"expiresAt"`     // 过期时间（Unix 毫秒，0=永不过期）
	CreatedBy string `gorm:"column:created_by;size:64" json:"createdBy"`                // 创建人
	CreatedAt int64  `gorm:"column:created_at" json:"createdAt"`                        // 创建时间（Unix 毫秒）
}

// TableName 指定 Ban 模型对应的数据库表名。
// 参数：无；返回：表名 "bans"。
func (Ban) TableName() string { return "bans" }

// Ban 封禁记录表。
//
// Scope=global 时 Site 为空，命中任何站点都拒绝；Scope=site 时只拒绝该站点。
// 自动封禁（auto）与高危规则封禁（rule_ban）一律全局，手动封禁可指定站点。
type Ban struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                        // 主键，自增
	IP         string `gorm:"column:ip;size:64;not null;index" json:"ip"`                // 被封禁的 IP，带索引
	Reason     string `gorm:"column:reason;size:255" json:"reason"`                      // 封禁原因
	Source     string `gorm:"column:source;size:16;not null" json:"source"`              // 封禁来源：auto 连击自动封禁 / manual 手动 / rule_ban 高危规则 / intel 威胁情报
	Scope      string `gorm:"column:scope;size:16;not null;default:global" json:"scope"` // 生效范围：global 全局 / site 指定站点，默认 global
	Site       string `gorm:"column:site;size:64;not null" json:"site"`                  // Scope=site 时的生效站点名
	HitCount   int    `gorm:"column:hit_count;not null;default:1" json:"hitCount"`       // 封禁期间的命中次数，默认 1
	CreatedAt  int64  `gorm:"column:created_at;not null" json:"createdAt"`               // 封禁开始时间（Unix 毫秒）
	ExpiresAt  int64  `gorm:"column:expires_at;not null" json:"expiresAt"`               // 封禁到期时间（Unix 毫秒）
	ReleasedAt int64  `gorm:"column:released_at" json:"releasedAt"`                      // 手动解封时间（0=未解封）
}

// TableName 指定 Event 模型对应的数据库表名。
// 参数：无；返回：表名 "events"。
func (Event) TableName() string { return "events" }

// Event 请求事件表（每次转发的访问与处置记录）。热路径，写入走原生 SQL。
type Event struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`        // 主键，自增
	TS         int64  `gorm:"column:ts;not null;index" json:"ts"`        // 事件时间（Unix 毫秒），带索引
	Site       string `gorm:"column:site;size:64" json:"site"`           // 站点名
	ClientIP   string `gorm:"column:client_ip;size:64" json:"clientIp"`  // 客户端 IP
	Method     string `gorm:"column:method;size:8" json:"method"`        // HTTP 方法
	Host       string `gorm:"column:host;size:128" json:"host"`          // 请求 Host
	Path       string `gorm:"column:path;size:1024" json:"path"`         // 请求路径
	Query      string `gorm:"column:query;size:2048" json:"query"`       // 查询字符串
	Status     int    `gorm:"column:status" json:"status"`               // 响应状态码
	Action     string `gorm:"column:action;size:16;index" json:"action"` // 处置动作（pass 放行 / block 拦截 / challenge 挑战等），带索引
	Score      int    `gorm:"column:score" json:"score"`                 // 风险得分
	Categories string `gorm:"column:categories;size:255" json:"-"`       // 命中的攻击类别（JSON 数组），不出现在 JSON 中
	RuleIDs    string `gorm:"column:rule_ids;size:512" json:"-"`         // 命中的规则 ID（JSON 数组），不出现在 JSON 中
	UA         string `gorm:"column:ua;size:512" json:"ua"`              // User-Agent
	Referer    string `gorm:"column:referer;size:512" json:"referer"`    // Referer
	ReqID      string `gorm:"column:req_id;size:64" json:"reqId"`        // 请求 ID，用于链路追踪
	LatencyUS  int64  `gorm:"column:latency_us" json:"latencyUs"`        // 上游响应耗时（微秒）
	Upstream   string `gorm:"column:upstream;size:255" json:"upstream"`  // 实际转发的上游地址
	Country    string `gorm:"column:country;size:64" json:"country"`     // 客户端 IP 属地（ISO 国家代码）
	Bytes      int64  `gorm:"column:bytes" json:"bytes"`                 // 响应字节数
	JA4        string `gorm:"column:ja4;size:64" json:"ja4"`             // TLS 客户端指纹（JA4，非 TLS 连接为空）
}

// TableName 指定 Stats1m 模型对应的数据库表名。
// 参数：无；返回：表名 "stats_1m"。
func (Stats1m) TableName() string { return "stats_1m" }

// Stats1m 分钟级流量聚合表（每分钟 × 每站点一行）。
type Stats1m struct {
	Minute     int64  `gorm:"column:minute;primaryKey;autoIncrement:false" json:"minute"` // 分钟时间戳（Unix 毫秒取整到分钟），联合主键
	Site       string `gorm:"column:site;primaryKey;size:64" json:"site"`                 // 站点名，联合主键
	Total      int64  `gorm:"column:total" json:"total"`                                  // 总请求数
	Passed     int64  `gorm:"column:passed" json:"passed"`                                // 放行请求数
	Blocked    int64  `gorm:"column:blocked" json:"blocked"`                              // 拦截请求数
	Challenged int64  `gorm:"column:challenged" json:"challenged"`                        // 下发人机挑战的请求数
	Status5xx  int64  `gorm:"column:status_5xx" json:"status5xx"`                         // 上游 5xx 响应数
	Categories string `gorm:"column:categories;size:512" json:"-"`                        // 各攻击类别分布（JSON），不出现在 JSON 中
	TopIPs     string `gorm:"column:top_ips;size:512" json:"-"`                           // 本分钟请求量最高的 IP 摘要（JSON），不出现在 JSON 中
	TopPaths   string `gorm:"column:top_paths;size:512" json:"-"`                         // 本分钟请求量最高的路径摘要（JSON），不出现在 JSON 中
}

// TableName 指定 AuditLog 模型对应的数据库表名。
// 参数：无；返回：表名 "audit_logs"。
func (AuditLog) TableName() string { return "audit_logs" }

// AuditLog 配置变更审计日志表。
type AuditLog struct {
	ID       uint   `gorm:"primaryKey;autoIncrement" json:"id"`                      // 主键，自增
	TS       int64  `gorm:"column:ts;not null;index" json:"ts"`                      // 操作时间（Unix 毫秒），带索引
	Operator string `gorm:"column:operator;size:64;not null" json:"operator"`        // 操作人
	ClientIP string `gorm:"column:client_ip;size:64" json:"clientIp"`                // 操作来源 IP
	Action   string `gorm:"column:action;size:32;not null" json:"action"`            // 动作类型（create/update/delete 等）
	Object   string `gorm:"column:object;size:32;not null" json:"object"`            // 操作对象类型（site/rule/setting 等）
	ObjectID string `gorm:"column:object_id;size:64" json:"objectId"`                // 操作对象 ID
	Before   string `gorm:"column:before;size:4096" json:"before"`                   // 变更前快照（JSON）
	After    string `gorm:"column:after;size:4096" json:"after"`                     // 变更后快照（JSON）
	Result   string `gorm:"column:result;size:16;not null;default:ok" json:"result"` // 操作结果：ok 成功 / 其他为失败描述，默认 ok
}

// TableName 指定 Setting 模型对应的数据库表名。
// 参数：无；返回：表名 "settings"。
func (Setting) TableName() string { return "settings" }

// Setting 键值配置表，带版本号用于热更新检测。
type Setting struct {
	Key       string `gorm:"column:key;primaryKey;size:64" json:"key"`         // 配置键，主键
	Value     string `gorm:"column:value;size:4096" json:"value"`              // 配置值
	Version   int64  `gorm:"column:version;not null;default:1" json:"version"` // 版本号，用于热更新检测，默认 1
	UpdatedAt int64  `gorm:"column:updated_at" json:"updatedAt"`               // 更新时间（Unix 毫秒）
}

// TableName 指定 SchemaMeta 模型对应的数据库表名。
// 参数：无；返回：表名 "schema_meta"。
func (SchemaMeta) TableName() string { return "schema_meta" }

// SchemaMeta 数据库迁移版本记录表。
type SchemaMeta struct {
	Key   string `gorm:"column:key;primaryKey;size:64" json:"key"` // 元数据键（如迁移项名称），主键
	Value string `gorm:"column:value;size:1024" json:"value"`      // 元数据值（如迁移版本号）
}

// TableName 指定 ConfigVersion 模型对应的数据库表名。
// 参数：无；返回：表名 "config_versions"。
func (ConfigVersion) TableName() string { return "config_versions" }

// ConfigVersion 配置快照表，用于回滚。
type ConfigVersion struct {
	Version   int64  `gorm:"column:version;primaryKey;autoIncrement" json:"version"` // 快照版本号，主键，自增
	Snapshot  string `gorm:"column:snapshot;not null" json:"snapshot"`               // 配置快照内容（JSON）
	Operator  string `gorm:"column:operator;size:64" json:"operator"`                // 创建快照的操作人
	Remark    string `gorm:"column:remark;size:255" json:"remark"`                   // 快照备注
	CreatedAt int64  `gorm:"column:created_at" json:"createdAt"`                     // 创建时间（Unix 毫秒）
}

// NotifyLog 告警通知发送记录表。
//
// 只记「发了什么、发给谁、成没成」，不存完整正文（邮件正文可能含大量 IP，
// 存库收益低）。Channel 预留 email/feishu/sms/wecom，方便后续扩展多渠道。
type NotifyLog struct {
	ID        uint   `gorm:"column:id;primaryKey;autoIncrement" json:"id"`                 // 主键，自增
	Channel   string `gorm:"column:channel;size:16;not null;default:email" json:"channel"` // 发送渠道：email/feishu/sms/wecom 等，默认 email
	Target    string `gorm:"column:target;size:255;not null" json:"target"`                // 接收方（如收件邮箱）
	Subject   string `gorm:"column:subject;size:255;not null" json:"subject"`              // 通知标题
	Summary   string `gorm:"column:summary;not null" json:"summary"`                       // 内容摘要（不含完整正文）
	Count     int    `gorm:"column:count;not null;default:0" json:"count"`                 // 本次通知聚合的事件条数，默认 0
	Status    string `gorm:"column:status;size:16;not null;default:ok" json:"status"`      // 发送结果：ok 成功 / fail 失败，默认 ok
	Error     string `gorm:"column:error;not null" json:"error"`                           // 失败原因（空=成功）
	CreatedAt int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`        // 发送时间（Unix 毫秒）
}

// TableName 指定 NotifyLog 模型对应的数据库表名。
// 参数：无；返回：表名 "notify_logs"。
func (NotifyLog) TableName() string { return "notify_logs" }

// SeclangPackage SecLang 规则包表：第三方 SecLang/CRS 插件包的元信息。
//
// 包内容（.conf 文本）落盘在 data/seclang/<slug>.conf，由 Coraza 与内嵌
// CRS 一起编译执行；本表只管生命周期（启停/计数/错误）。
type SeclangPackage struct {
	ID        uint   `gorm:"primaryKey;autoIncrement" json:"id"`                              // 主键，自增
	Name      string `gorm:"column:name;size:128;not null" json:"name"`                       // 规则包显示名
	Slug      string `gorm:"column:slug;size:64;not null;uniqueIndex" json:"slug"`            // 规则包短标识（对应 data/seclang/<slug>.conf 文件名），唯一索引
	Vendor    string `gorm:"column:vendor;size:64;not null;default:''" json:"vendor"`         // 维护方/来源标识，默认空
	Version   string `gorm:"column:version;size:32;not null;default:'1'" json:"version"`      // 规则包版本，默认 "1"
	RuleCount int    `gorm:"column:rule_count;not null;default:0" json:"ruleCount"`           // 包内规则条数，默认 0
	Enabled   int    `gorm:"column:enabled;not null;default:1" json:"enabled"`                // 是否启用：1 启用 / 0 停用，默认 1
	LastError string `gorm:"column:last_error;size:255;not null;default:''" json:"lastError"` // 上次加载/编译的错误信息（空=正常）
	Note      string `gorm:"column:note;size:255;not null;default:''" json:"note"`            // 备注，默认空
	CreatedBy string `gorm:"column:created_by;size:64;not null;default:''" json:"createdBy"`  // 安装人，默认空
	CreatedAt int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`           // 安装时间（Unix 毫秒）
	UpdatedAt int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`           // 更新时间（Unix 毫秒）
}

// TableName 指定 SeclangPackage 模型对应的数据库表名。
// 参数：无；返回：表名 "seclang_packages"。
func (SeclangPackage) TableName() string { return "seclang_packages" }

// TableName 指定 AccessPolicy 模型对应的数据库表名。
// 参数：无；返回：表名 "access_policies"。
func (AccessPolicy) TableName() string { return "access_policies" }

// AccessPolicy 精准访问控制策略。
//
// Conditions 是 JSON 条件树，结构见 internal/policy.Group：
// {"logic":"and","items":[{"field":"path","op":"prefix","value":"/api"}],"groups":[]}。
// 数据面在 Reload 时编译成不可变快照，请求路径不解析 JSON、不查库。
type AccessPolicy struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                                      // 主键，自增
	Name       string `gorm:"column:name;size:128;not null" json:"name"`                                               // 策略名称
	Site       string `gorm:"column:site;size:64;not null;default:''" json:"site"`                                     // 生效站点名，空串=所有站点
	Priority   int    `gorm:"column:priority;not null;default:100" json:"priority"`                                    // 优先级，数字小的先匹配
	Enabled    int    `gorm:"column:enabled;not null;default:1" json:"enabled"`                                        // 是否启用：1 启用 / 0 停用
	Action     string `gorm:"column:action;size:16;not null;default:'block'" json:"action"`                            // allow/block/challenge/log/ban/auth/rate_limit
	Conditions string `gorm:"column:conditions;not null;default:'{\"logic\":\"and\",\"items\":[]}'" json:"conditions"` // 条件树 JSON
	// Config 动作附加参数（JSON）：auth 存认证方式与 bcrypt 密码哈希，rate_limit 存
	// 窗口/阈值/超限动作，其余动作保持空串。语义见 internal/policy/actions.go。
	// 不带 default tag：清空配置时零值必须能落库（同 Site.BehindCDN 的坑）。
	Config    string `gorm:"column:config;size:2048;not null" json:"config"`                 // 动作参数 JSON
	Note      string `gorm:"column:note;size:255;not null;default:''" json:"note"`           // 备注
	HitCount  int64  `gorm:"column:hit_count;not null;default:0" json:"hitCount"`            // 累计命中次数
	LastHitAt int64  `gorm:"column:last_hit_at;not null;default:0" json:"lastHitAt"`         // 最近命中时间（Unix 毫秒）
	CreatedBy string `gorm:"column:created_by;size:64;not null;default:''" json:"createdBy"` // 创建人
	CreatedAt int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`          // 创建时间（Unix 毫秒）
	UpdatedAt int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`          // 更新时间（Unix 毫秒）
}

// TableName 指定 BotPolicy 模型对应的数据库表名。
// 参数：无；返回：表名 "bot_policies"。
func (BotPolicy) TableName() string { return "bot_policies" }

// BotPolicy Bot 识别与处置策略。
//
// MatchType 支持 ua / path / ip / rdns；Pattern 是正则表达式（rdns 时匹配域名后缀）。
// Category 用于面板分类：search/ai/monitor/scraper/malicious/unknown。
type BotPolicy struct {
	ID        uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                 // 主键，自增
	Name      string `gorm:"column:name;size:128;not null" json:"name"`                          // 策略名称
	Site      string `gorm:"column:site;size:64;not null;default:''" json:"site"`                // 生效站点名，空串=所有站点
	Category  string `gorm:"column:category;size:32;not null;default:'unknown'" json:"category"` // Bot 分类
	Action    string `gorm:"column:action;size:16;not null;default:'challenge'" json:"action"`   // allow/log/challenge/block/ban
	MatchType string `gorm:"column:match_type;size:16;not null;default:'ua'" json:"matchType"`   // ua/path/ip/rdns
	Pattern   string `gorm:"column:pattern;size:512;not null" json:"pattern"`                    // 正则或域名后缀
	Priority  int    `gorm:"column:priority;not null;default:100" json:"priority"`               // 优先级，数字小的先匹配
	Enabled   int    `gorm:"column:enabled;not null;default:1" json:"enabled"`                   // 是否启用
	Note      string `gorm:"column:note;size:255;not null;default:''" json:"note"`               // 备注
	CreatedBy string `gorm:"column:created_by;size:64;not null;default:''" json:"createdBy"`     // 创建人
	CreatedAt int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`              // 创建时间（Unix 毫秒）
	UpdatedAt int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`              // 更新时间（Unix 毫秒）
}

// TableName 指定 BotHoneypot 模型对应的数据库表名。
// 参数：无；返回：表名 "bot_honeypots"。
func (BotHoneypot) TableName() string { return "bot_honeypots" }

// BotHoneypot 蜜罐路径：正常用户不会访问，命中即视为恶意 Bot。
type BotHoneypot struct {
	ID        uint   `gorm:"primaryKey;autoIncrement" json:"id"`                             // 主键，自增
	Site      string `gorm:"column:site;size:64;not null;default:''" json:"site"`            // 生效站点名，空串=所有站点
	Path      string `gorm:"column:path;size:255;not null" json:"path"`                      // 蜜罐路径，支持 * 结尾前缀匹配
	Note      string `gorm:"column:note;size:255;not null;default:''" json:"note"`           // 备注
	Enabled   int    `gorm:"column:enabled;not null;default:1" json:"enabled"`               // 是否启用
	CreatedBy string `gorm:"column:created_by;size:64;not null;default:''" json:"createdBy"` // 创建人
	CreatedAt int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`          // 创建时间（Unix 毫秒）
}

// TableName 指定 CacheRule 模型对应的数据库表名。
// 参数：无；返回：表名 "cache_rules"。
func (CacheRule) TableName() string { return "cache_rules" }

// CacheRule 页面缓存规则。
//
// Kind 支持 suffix/exact/prefix/regex/directory/guest：
// suffix 按后缀、exact 完全相等、prefix 前缀、regex 正则、directory 目录、
// guest 仅匿名请求（无 Cookie）可缓存。
type CacheRule struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                             // 主键，自增
	Name       string `gorm:"column:name;size:128;not null" json:"name"`                      // 规则名称
	Site       string `gorm:"column:site;size:64;not null;default:''" json:"site"`            // 生效站点名，空串=所有站点
	Kind       string `gorm:"column:kind;size:16;not null;default:'suffix'" json:"kind"`      // 匹配类型
	Pattern    string `gorm:"column:pattern;size:512;not null" json:"pattern"`                // 匹配表达式
	TTLSeconds int    `gorm:"column:ttl_seconds;not null;default:300" json:"ttlSeconds"`      // 缓存有效期（秒）
	Priority   int    `gorm:"column:priority;not null;default:100" json:"priority"`           // 优先级，数字小的先匹配
	Enabled    int    `gorm:"column:enabled;not null;default:1" json:"enabled"`               // 是否启用
	Note       string `gorm:"column:note;size:255;not null;default:''" json:"note"`           // 备注
	CreatedBy  string `gorm:"column:created_by;size:64;not null;default:''" json:"createdBy"` // 创建人
	CreatedAt  int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`          // 创建时间（Unix 毫秒）
	UpdatedAt  int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`          // 更新时间（Unix 毫秒）
}

// TableName 指定 SiteUpstream 模型对应的数据库表名。
// 参数：无；返回：表名 "site_upstreams"。
func (SiteUpstream) TableName() string { return "site_upstreams" }

// SiteUpstream 站点回源上游（双链路/多线路）。
//
// 同一站点可配置多条：Line 标识电信/联通/移动/BGP，Weight 做加权，
// Priority 数字小的优先；全部不可用时按顺序兜底，避免单线路故障中断业务。
type SiteUpstream struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                               // 主键，自增
	SiteID     uint   `gorm:"column:site_id;not null;index" json:"siteId"`                      // 所属站点 ID
	Addr       string `gorm:"column:addr;size:255;not null" json:"addr"`                        // 上游地址 http(s)://host:port
	Line       string `gorm:"column:line;size:16;not null;default:'bgp'" json:"line"`           // 线路：telecom/unicom/mobile/bgp
	Weight     int    `gorm:"column:weight;not null;default:1" json:"weight"`                   // 权重，越大越优先
	Priority   int    `gorm:"column:priority;not null;default:100" json:"priority"`             // 优先级，数字小的先使用
	ProbePath  string `gorm:"column:probe_path;size:255;not null;default:''" json:"probePath"`  // 健康探测路径（空=上游根路径）
	ProbeCodes string `gorm:"column:probe_codes;size:64;not null;default:''" json:"probeCodes"` // 健康判定状态码列表（逗号分隔；空=<500 即健康）
	HTTP2      int    `gorm:"column:http2;not null;default:0" json:"http2"`                     // 回源尝试 HTTP/2（gRPC/h2c 后端用）
	Enabled    int    `gorm:"column:enabled;not null;default:1" json:"enabled"`                 // 是否启用
	CreatedAt  int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`            // 创建时间（Unix 毫秒）
	UpdatedAt  int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`            // 更新时间（Unix 毫秒）
}

// TableName 指定 Node 模型对应的数据库表名。
// 参数：无；返回：表名 "nodes"。
func (Node) TableName() string { return "nodes" }

// APIToken API 访问令牌表：供 OpenAPI（/api/v1 与既有 /api 路由）与 MCP 客户端
// 以 Bearer 方式访问控制面，无需交互式登录会话。
//
// 明文令牌只在创建时返回一次，库里只存 SHA-256 摘要（token_hash 唯一索引）；
// Scopes 支持 "read"（默认）与 "read,write"；吊销以 revoked_at 时间戳表示。
type APIToken struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                             // 主键，自增
	Name       string `gorm:"column:name;size:64;not null" json:"name"`                       // 令牌名称（用途备注）
	TokenHash  string `gorm:"column:token_hash;size:64;not null;uniqueIndex" json:"-"`        // SHA-256 摘要（hex），不出现在 JSON 中
	Scopes     string `gorm:"column:scopes;size:32;not null;default:read" json:"scopes"`      // 权限域：read / read,write
	CreatedBy  string `gorm:"column:created_by;size:64;not null;default:''" json:"createdBy"` // 创建人
	CreatedAt  int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`          // 创建时间（Unix 毫秒）
	LastUsedAt int64  `gorm:"column:last_used_at;not null;default:0" json:"lastUsedAt"`       // 最近使用时间（0=从未使用）
	RevokedAt  int64  `gorm:"column:revoked_at;not null;default:0" json:"revokedAt"`          // 吊销时间（0=未吊销）
}

// TableName 指定 APIToken 模型对应的数据库表名。
// 参数：无；返回：表名 "api_tokens"。
func (APIToken) TableName() string { return "api_tokens" }

// Node 接入节点：控制面登记数据面节点，Agent 通过心跳上报存活状态。
//
// Status 由心跳时间推导：online（5 分钟内）/ offline（超时）/ disabled（手动停用）。
type Node struct {
	ID            uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                     // 主键，自增
	Name          string `gorm:"column:name;size:64;not null;uniqueIndex" json:"name"`                   // 节点名称，唯一
	Address       string `gorm:"column:address;size:255;not null;default:''" json:"address"`             // 数据面地址/IP
	Line          string `gorm:"column:line;size:16;not null;default:'bgp'" json:"line"`                 // 线路：telecom/unicom/mobile/bgp
	Region        string `gorm:"column:region;size:64;not null;default:''" json:"region"`                // 地域
	Weight        int    `gorm:"column:weight;not null;default:1" json:"weight"`                         // 调度权重
	Status        string `gorm:"column:status;size:16;not null:default:'offline'" json:"status"`         // online/offline/disabled
	LastHeartbeat int64  `gorm:"column:last_heartbeat;not null:default:0" json:"lastHeartbeat"`          // 最近心跳（Unix 毫秒）
	Version       string `gorm:"column:version;size:32;not null:default:''" json:"version"`              // 节点程序版本
	ConfigVersion string `gorm:"column:config_version;size:32;not null:default:''" json:"configVersion"` // 节点最近一次拉取的配置版本
	EventCount    int64  `gorm:"column:event_count;not null:default:0" json:"eventCount"`                // 累计汇聚的事件数
	LastEventAt   int64  `gorm:"column:last_event_at;not null:default:0" json:"lastEventAt"`             // 最近一条事件时间（Unix 毫秒）
	Note          string `gorm:"column:note;size:255;not null:default:''" json:"note"`                   // 备注
	CreatedAt     int64  `gorm:"column:created_at;not null:default:0" json:"createdAt"`                  // 创建时间（Unix 毫秒）
	UpdatedAt     int64  `gorm:"column:updated_at;not null:default:0" json:"updatedAt"`                  // 更新时间（Unix 毫秒）
}

// Ja4Rule JA4 指纹运营规则：对单个 TLS 客户端指纹做 block/allow/observe 三态处置。
//
// 优先级高于内置恶意清单（block_builtin 只拦 malware 类）与全局 blocklist 逗号串；
// action=allow 同时豁免 JA4 拦截与人机校验软门禁（放行已知良性工具/监控探针）；
// action=observe 只记录不拦截，用于灰度观察某指纹的流量行为。
type Ja4Rule struct {
	Fingerprint string `gorm:"primaryKey;column:fingerprint;size:40" json:"fingerprint"`    // JA4 指纹（t13d1516h2_8daaf6152771_b186095c22b2 格式）
	Category    string `gorm:"column:category;size:32;not null;default:''" json:"category"` // 分类：script/browser/malware/vpn/iot/system/custom
	Action      string `gorm:"column:action;size:16;not null;default:block" json:"action"`  // 处置：block / allow / observe
	Remark      string `gorm:"column:remark;size:255;not null;default:''" json:"remark"`    // 备注
	Source      string `gorm:"column:source;size:32;not null;default:manual" json:"source"` // 来源：manual（手动）/ event（事件页一键封禁）
	Enabled     int    `gorm:"column:enabled;not null;default:1" json:"enabled"`            // 是否启用
	CreatedAt   int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`       // 创建时间（Unix 毫秒）
	UpdatedAt   int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`       // 更新时间（Unix 毫秒）
}

// TableName 指定 Ja4Rule 模型对应的数据库表名。
// 参数：无；返回：表名 "ja4_rules"。
func (Ja4Rule) TableName() string { return "ja4_rules" }

// RulePack 远程规则包订阅：定时拉取外部规则源，SHA-256 校验通过后导入既有
// SecLang 包管理链路（internal/detect/seclang.go），Reload 后生效。
type RulePack struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                              // 主键，自增
	Name       string `gorm:"column:name;size:64;not null" json:"name"`                        // 订阅名称
	SourceURL  string `gorm:"column:source_url;size:512;not null;default:''" json:"sourceUrl"` // 规则包下载地址（http/https）
	SHA256     string `gorm:"column:sha256;size:64;not null;default:''" json:"sha256"`         // 期望摘要（hex；空=不校验）
	Format     string `gorm:"column:format;size:16;not null;default:seclang" json:"format"`    // 包格式：seclang / yaml
	Enabled    int    `gorm:"column:enabled;not null;default:1" json:"enabled"`                // 是否启用同步
	LastSyncAt int64  `gorm:"column:last_sync_at;not null;default:0" json:"lastSyncAt"`        // 最近成功同步时间（Unix 毫秒）
	LastError  string `gorm:"column:last_error;size:512;not null;default:''" json:"lastError"` // 最近一次同步的错误信息（空=成功）
	CreatedAt  int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`           // 创建时间（Unix 毫秒）
	UpdatedAt  int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`           // 更新时间（Unix 毫秒）
}

// TableName 指定 RulePack 模型对应的数据库表名。
// 参数：无；返回：表名 "rulepacks"。
func (RulePack) TableName() string { return "rulepacks" }

// 菜单类型常量：目录、菜单、按钮、外链四类，见 Menu.MenuType。
const (
	MenuTypeCatalog = "catalog" // 目录：仅作菜单分组，可带路由前缀
	MenuTypeMenu    = "menu"    // 菜单：访问路由 + 模板视图
	MenuTypeButton  = "button"  // 按钮：权限码，不出现在路由与菜单栏
	MenuTypeLink    = "link"    // 外链：Path 存完整 URL，新窗口打开
)

// TableName 指定 Role 模型对应的数据库表名。
// 参数：无；返回：表名 "sys_roles"。
func (Role) TableName() string { return "sys_roles" }

// Role 后台角色表（RBAC 的角色主体）。
//
// code=admin 的内置角色在权限校验层直接放行全部权限，不依赖 sys_role_menus；
// 其余角色的权限 = 关联菜单（含按钮）上的 perm_code 集合。
type Role struct {
	ID        uint   `gorm:"primaryKey;autoIncrement" json:"id"`                       // 主键，自增
	Name      string `gorm:"column:name;size:64;not null" json:"name"`                 // 角色显示名（如 运维值班）
	Code      string `gorm:"column:code;size:32;not null;uniqueIndex" json:"code"`     // 角色码（唯一，如 admin/ops/viewer）
	Remark    string `gorm:"column:remark;size:255;not null;default:''" json:"remark"` // 备注说明
	Builtin   int    `gorm:"column:builtin;not null;default:0" json:"builtin"`         // 1 内置角色（不可删除，admin 不可改 code）
	Status    int    `gorm:"column:status;not null;default:1" json:"status"`           // 1 启用 / 0 停用，默认 1
	CreatedAt int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`    // 创建时间（Unix 毫秒）
	UpdatedAt int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`    // 更新时间（Unix 毫秒）
}

// TableName 指定 Menu 模型对应的数据库表名。
// 参数：无；返回：表名 "sys_menus"。
func (Menu) TableName() string { return "sys_menus" }

// Menu 后台菜单表：目录 / 菜单 / 按钮 / 外链四种节点的统一存储。
//
// 菜单节点带访问路由（Path）与模板视图（Component，对应前端 views 下的组件路径）；
// 按钮节点带权限码（PermCode，如 "site:write"），是按钮级权限的授权载体；
// 菜单节点也可以带 PermCode 作为进入该页面的权限门禁。
type Menu struct {
	ID        uint   `gorm:"primaryKey;autoIncrement" json:"id"`                             // 主键，自增
	ParentID  uint   `gorm:"column:parent_id;not null;default:0;index" json:"parentId"`      // 父节点 ID，0 = 根节点，带索引
	Name      string `gorm:"column:name;size:64;not null" json:"name"`                       // 显示名（如 站点管理）
	MenuType  string `gorm:"column:menu_type;size:16;not null;default:menu" json:"menuType"` // 节点类型：catalog/menu/button/link，默认 menu
	Path      string `gorm:"column:path;size:128;not null;default:''" json:"path"`           // 访问路由（菜单为前端路由 path；外链存完整 URL；目录存前缀）
	Component string `gorm:"column:component;size:128;not null;default:''" json:"component"` // 模板视图（前端 views 下组件路径，如 waf/site/index；目录/按钮/外链为空）
	PermCode  string `gorm:"column:perm_code;size:64;not null;default:''" json:"permCode"`   // 权限码（按钮必填；菜单可选，作为页面访问门禁）
	TitleKey  string `gorm:"column:title_key;size:64;not null;default:''" json:"titleKey"`   // 国际化 key（如 menus.waf.sites；空 = 直接显示 Name 原文）
	Icon      string `gorm:"column:icon;size:64;not null;default:''" json:"icon"`            // 菜单图标
	SortOrder int    `gorm:"column:sort_order;not null;default:0" json:"sortOrder"`          // 排序，数字小的靠前
	Visible   int    `gorm:"column:visible;not null;default:1" json:"visible"`               // 1 在菜单栏显示 / 0 隐藏（路由仍生效），默认 1
	Status    int    `gorm:"column:status;not null;default:1" json:"status"`                 // 1 启用 / 0 停用（停用后不进路由与权限），默认 1
	Builtin   int    `gorm:"column:builtin;not null;default:0" json:"builtin"`               // 1 内置菜单（不可删除，可改显示属性）
	CreatedAt int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`          // 创建时间（Unix 毫秒）
	UpdatedAt int64  `gorm:"column:updated_at;not null;default:0" json:"updatedAt"`          // 更新时间（Unix 毫秒）
}

// TableName 指定 RoleMenu 模型对应的数据库表名。
// 参数：无；返回：表名 "sys_role_menus"。
func (RoleMenu) TableName() string { return "sys_role_menus" }

// RoleMenu 角色-菜单关联表：给角色授权的载体，一个角色多行菜单。
type RoleMenu struct {
	RoleID uint `gorm:"column:role_id;primaryKey" json:"roleId"` // 角色 ID，联合主键
	MenuID uint `gorm:"column:menu_id;primaryKey" json:"menuId"` // 菜单 ID，联合主键
}
