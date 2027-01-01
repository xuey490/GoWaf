package handler

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gowaf/internal/admin/middleware"
	"gowaf/internal/admin/response"
	"gowaf/internal/respfilter"
	"gowaf/internal/runtime"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
	"gowaf/internal/tamper"
)

// allowedSettingKeys 允许通过 HTTP 修改的设置键白名单，防止写入任意键污染配置。
// 各键名与取值语义定义见 internal/runtime。
var allowedSettingKeys = map[string]struct{}{
	runtime.KeyMode:                  {},
	runtime.KeyPageChallengeHTML:     {},
	runtime.KeyPageCaptchaHTML:       {},
	runtime.KeyPageWaitingHTML:       {},
	runtime.KeyPageError502HTML:      {},
	runtime.KeyWSRequirePass:         {},
	runtime.KeyBlockScore:            {},
	runtime.KeyChallengeScore:        {},
	runtime.KeySampleRate:            {},
	runtime.KeyIPRPS:                 {},
	runtime.KeyIPBurst:               {},
	runtime.KeyIPPerMinute:           {},
	runtime.KeyChallengeRPS:          {},
	runtime.KeyChallengePerMinute:    {},
	runtime.KeyChallengeReferer:      {},
	runtime.KeyChallengeRefererAllow: {},
	runtime.KeyChallEnvCheck:         {},
	runtime.KeyChallMinElapsed:       {},
	runtime.KeyChallBehavior:         {},
	runtime.KeyCaptchaProvider:       {},
	runtime.KeyCaptchaSiteKey:        {},
	runtime.KeyCaptchaSecretKey:      {},
	runtime.KeyAutoBan:               {},
	runtime.KeyBanThreshold:          {},
	runtime.KeyBanWindow:             {},
	runtime.KeyBanTTL:                {},
	runtime.KeyBanMaxStrikes:         {},
	runtime.KeyBanStrikeReset:        {},
	runtime.KeyCRSEnabled:            {},
	runtime.KeyCRSMode:               {},
	runtime.KeyCRSParanoia:           {},
	runtime.KeyCRSMethods:            {},

	// CRS 性能治理（调度闸门）
	runtime.KeyCRSPrescreen:    {},
	runtime.KeyCRSSkipStatic:   {},
	runtime.KeyCRSBodyTextOnly: {},
	runtime.KeyCRSSafeDataURI:  {},
	runtime.KeyCRSExcludePaths: {},
	runtime.KeyCRSRemoveRanges: {},

	// 引擎加固与 libinjection 语义检测通道
	runtime.KeyEngineTimeoutMS: {},
	runtime.KeyEngineFailMode:  {},
	runtime.KeyLibiEnabled:     {},
	runtime.KeyLibiSQLiScore:   {},
	runtime.KeyLibiXSSScore:    {},

	// 语义检测通道（命令注入/RCE/XXE/SSRF/SSTI/表达式/反序列化）
	runtime.KeySemEnabled:    {},
	runtime.KeySemCmdiScore:  {},
	runtime.KeySemRCEScore:   {},
	runtime.KeySemSSRFScore:  {},
	runtime.KeySemXXEScore:   {},
	runtime.KeySemSSTIScore:  {},
	runtime.KeySemExprScore:  {},
	runtime.KeySemDeserScore: {},

	// 语义通道 v1.6.3 扩类（穿越/包含/NoSQL/LDAP/XPath/CRLF/重定向/原型链/走私/Webshell/GraphQL/提示注入）
	runtime.KeySemTraverScore:       {},
	runtime.KeySemLFIScore:          {},
	runtime.KeySemNoSQLiScore:       {},
	runtime.KeySemLDAPiScore:        {},
	runtime.KeySemXPathScore:        {},
	runtime.KeySemCRLFScore:         {},
	runtime.KeySemOpenRedirectScore: {},
	runtime.KeySemPrototypeScore:    {},
	runtime.KeySemSmuggScore:        {},
	runtime.KeySemWebshellScore:     {},
	runtime.KeySemGraphQLiScore:     {},
	runtime.KeySemPromptScore:       {},

	// 语义通道 v1.7 扩类（XSLT/SSI/CSV 公式/JNDI/JWT/Shellshock/类加载/远程文件包含/XQuery/HTTPoxy）
	runtime.KeySemXSLTScore:      {},
	runtime.KeySemSSIScore:       {},
	runtime.KeySemCSVIScore:      {},
	runtime.KeySemJNDIScore:      {},
	runtime.KeySemJWTScore:       {},
	runtime.KeySemShellshkScore:  {},
	runtime.KeySemClassloadScore: {},
	runtime.KeySemRFIScore:       {},
	runtime.KeySemXQueryScore:    {},
	runtime.KeySemHttpoxyScore:   {},

	// 运行时插件
	runtime.KeyPluginEnabled: {},

	// 响应体敏感信息过滤
	runtime.KeyRespFilterEnabled:  {},
	runtime.KeyRespFilterMode:     {},
	runtime.KeyRespFilterMaxBytes: {},
	runtime.KeyRespFilterExclude:  {},
	runtime.KeyRespFilterCats:     {},

	// 动态防护（HTML/JS 动态加密）
	runtime.KeyDProtEnabled:   {},
	runtime.KeyDProtMaxBytes:  {},
	runtime.KeyDProtExclude:   {},
	runtime.KeyDProtChallenge: {},

	// 检测前多层解码
	runtime.KeyDecodeEnabled: {},
	runtime.KeyDecodeDepth:   {},
	runtime.KeyDecodeBytes:   {},

	// 网页防篡改
	runtime.KeyTamperEnabled:  {},
	runtime.KeyTamperMode:     {},
	runtime.KeyTamperPaths:    {},
	runtime.KeyTamperMaxBytes: {},

	runtime.KeyIntelBanOnHit: {},
	runtime.KeyIntelBanTTL:   {},

	runtime.KeyNotifyEnabled:  {},
	runtime.KeyNotifyHost:     {},
	runtime.KeyNotifyPort:     {},
	runtime.KeyNotifyUser:     {},
	runtime.KeyNotifyPass:     {},
	runtime.KeyNotifyFrom:     {},
	runtime.KeyNotifyTo:       {},
	runtime.KeyNotifyTLS:      {},
	runtime.KeyNotifySubject:  {},
	runtime.KeyNotifyMinScore: {},
	runtime.KeyNotifyWindow:   {},
	runtime.KeyNotifyCooldown: {},

	// webhook 告警渠道（飞书/钉钉/企业微信/通用）
	runtime.KeyNotifyWebhookEnabled: {},
	runtime.KeyNotifyFeishuURL:      {},
	runtime.KeyNotifyFeishuSecret:   {},
	runtime.KeyNotifyDingURL:        {},
	runtime.KeyNotifyDingSecret:     {},
	runtime.KeyNotifyWecomURL:       {},
	runtime.KeyNotifyGenericURL:     {},

	// ACME 证书自动签发
	runtime.KeyACMEEmail:     {},
	runtime.KeyACMEDirectory: {},

	// Bot 管理
	runtime.KeyBotEnabled:        {},
	runtime.KeyBotVerifyRDNS:     {},
	runtime.KeyBotScoreThreshold: {},
	runtime.KeyBotAction:         {},
	runtime.KeyBotWindow:         {},
	runtime.KeyBotCacheTTL:       {},

	// 页面缓存与压缩
	runtime.KeyCacheEnabled:     {},
	runtime.KeyCacheMaxBytes:    {},
	runtime.KeyCacheMaxObject:   {},
	runtime.KeyCacheDefaultTTL:  {},
	runtime.KeyCacheCompress:    {},
	runtime.KeyCacheBrotli:      {},
	runtime.KeyCacheWebP:        {},
	runtime.KeyCacheCompressMin: {},

	// 多上游与节点
	runtime.KeyUpstreamHealth:   {},
	runtime.KeyNodeHeartbeatTTL: {},
	runtime.KeyNodeAgentToken:   {},

	// JA4 TLS 客户端指纹
	runtime.KeyJA4Enabled:      {},
	runtime.KeyJA4Blocklist:    {},
	runtime.KeyJA4BlockBuiltin: {},
	// 控制台统一认证（OIDC）
	runtime.KeyOIDCEnabled:      {},
	runtime.KeyOIDCIssuer:       {},
	runtime.KeyOIDCClientID:     {},
	runtime.KeyOIDCClientSecret: {},
	runtime.KeyOIDCRedirectURL:  {},
	runtime.KeyOIDCScopes:       {},
	runtime.KeyOIDCAutoCreate:   {},
	runtime.KeyOIDCRole:         {},

	// 请求防重放
	runtime.KeyReplayEnabled: {},
	runtime.KeyReplayWindow:  {},
	runtime.KeyReplayHeader:  {},

	// 等候室（并发阈值排队）
	runtime.KeyWaitEnabled:  {},
	runtime.KeyWaitMax:      {},
	runtime.KeyWaitTimeout:  {},
	runtime.KeyWaitInterval: {},

	// 日志外发（Syslog RFC5424 / Kafka）
	runtime.KeyLogShipEnabled:        {},
	runtime.KeyLogShipMinAction:      {},
	runtime.KeyLogShipSyslogEnabled:  {},
	runtime.KeyLogShipSyslogAddr:     {},
	runtime.KeyLogShipSyslogProto:    {},
	runtime.KeyLogShipSyslogFacility: {},
	runtime.KeyLogShipSyslogHostname: {},
	runtime.KeyLogShipKafkaEnabled:   {},
	runtime.KeyLogShipKafkaBrokers:   {},
	runtime.KeyLogShipKafkaTopic:     {},
	runtime.KeyLogShipQueueSize:      {},

	// 人机校验挑战降级链与验证码
	runtime.KeyChallChain:           {},
	runtime.KeyCaptchaFailThreshold: {},
	runtime.KeyCaptchaFailWindow:    {},
}

// SettingsGet 返回全部设置与引擎概要。
// 参数 c：Gin 上下文，无查询参数。
// 返回：settings 键值表（SMTP 密码以掩码 ****** 回显）、engine 引擎信息、
// demo 与 banner 演示模式标志。
// 路由：GET /api/settings。
func (s *Server) SettingsGet(c *gin.Context) {
	sm := s.RT.Settings()
	out := make(map[string]string, len(sm))
	for k, v := range sm {
		out[k] = v
	}
	// SMTP 密码不回显明文：面板只显示掩码，保存时留空/保持掩码即不修改。
	if out[runtime.KeyNotifyPass] != "" {
		out[runtime.KeyNotifyPass] = "******"
	}
	// webhook 签名密钥同样只回显掩码（飞书/钉钉加签密钥）。
	if out[runtime.KeyNotifyFeishuSecret] != "" {
		out[runtime.KeyNotifyFeishuSecret] = "******"
		out[runtime.KeyOIDCClientSecret] = "******"
	}
	if out[runtime.KeyNotifyDingSecret] != "" {
		out[runtime.KeyNotifyDingSecret] = "******"
	}
	// Agent 令牌同样只显示掩码，避免后台只读账号拿到节点接入凭证。
	if out[runtime.KeyNodeAgentToken] != "" {
		out[runtime.KeyNodeAgentToken] = "******"
	}
	// 第三方验证码密钥同样只回显掩码。
	if out[runtime.KeyCaptchaSecretKey] != "" {
		out[runtime.KeyCaptchaSecretKey] = "******"
	}
	// 补上只读展示项
	out[runtime.KeyMode] = s.RT.Engine.Mode()
	response.OK(c, gin.H{
		"settings": out,
		"engine":   s.RT.Engine.Info(),
		"demo":     s.Cfg.Demo.Enabled,
		"banner":   s.Cfg.Demo.Banner,
	})
}

// SettingsUpdate 批量修改设置并触发热加载。
// 参数 c：Gin 上下文，请求体为 key-value 对象，仅白名单内的键可写。
// 返回：全部成功返回 200 与最新设置及当前模式；任一键校验失败或落库失败即整体终止
// （此前已写入的键不回滚）；保存成功但重载失败返回 500 并提示。
// 路由：PUT /api/settings（要求 settings:write 权限，经 CSRF/DemoGuard/审计中间件）。
func (s *Server) SettingsUpdate(c *gin.Context) {
	var in map[string]string
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "参数格式错误，应为 key-value 对象")
		return
	}
	if len(in) == 0 {
		response.BadRequest(c, "没有需要修改的项")
		return
	}

	for k, v := range in {
		if _, ok := allowedSettingKeys[k]; !ok {
			response.BadRequest(c, "不支持的设置项: "+k)
			return
		}
		// 密码框拿到的是掩码，说明用户没动过这一项
		if (k == runtime.KeyNotifyPass || k == runtime.KeyNodeAgentToken ||
			k == runtime.KeyNotifyFeishuSecret || k == runtime.KeyNotifyDingSecret ||
			k == runtime.KeyOIDCClientSecret || k == runtime.KeyCaptchaSecretKey) && v == "******" {
			continue
		}
		if msg := validateSetting(k, v); msg != "" {
			response.BadRequest(c, msg)
			return
		}
		if err := s.touchSettings(k, v, c.GetString(middleware.CtxUserName)); err != nil {
			s.failDB(c, err)
			return
		}
	}

	// 快照，供回滚
	snapshot, _ := json.Marshal(s.RT.Settings())
	s.Store.Gorm().Create(&model.ConfigVersion{
		Snapshot:  string(snapshot),
		Operator:  c.GetString(middleware.CtxUserName),
		Remark:    "settings update",
		CreatedAt: store.NowMS(),
	})

	if err := s.reloadRuntime(c); err != nil {
		response.Internal(c, "设置已保存但重载失败: "+err.Error())
		return
	}
	c.Set(middleware.CtxAuditObj, "settings")
	response.OK(c, gin.H{"settings": s.RT.Settings(), "mode": s.RT.Engine.Mode()})
}

// validateSetting 校验单个设置项取值的格式与范围，避免把系统调到不可用。
// 参数 key：设置键名；value：待写入的字符串值。
// 返回：空串表示合法；否则返回可直接展示给前端的中文错误信息。
func validateSetting(key, value string) string {
	switch key {
	case runtime.KeyMode:
		if value != "observe" && value != "protect" {
			return "engine.mode 只能是 observe 或 protect"
		}
	case runtime.KeyBlockScore, runtime.KeyChallengeScore:
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 || n > 1000 {
			return key + " 必须是 1~1000 的整数"
		}
	case runtime.KeySampleRate:
		f, err := strconv.ParseFloat(value, 64)
		if err != nil || f < 0 || f > 1 {
			return "sample_rate 必须是 0~1 之间"
		}
	case runtime.KeyIPRPS, runtime.KeyIPBurst, runtime.KeyIPPerMinute,
		runtime.KeyChallengeRPS, runtime.KeyChallengePerMinute,
		runtime.KeyBanThreshold, runtime.KeyBanWindow, runtime.KeyBanTTL,
		runtime.KeyBanMaxStrikes, runtime.KeyBanStrikeReset:
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return key + " 必须是非负整数"
		}
	case runtime.KeyCRSEnabled:
		if value != "true" && value != "false" {
			return "engine.crs.enabled 只能是 true 或 false"
		}
	case runtime.KeyCRSMode:
		if value != "block" && value != "log" {
			return "engine.crs.mode 只能是 block 或 log"
		}
	case runtime.KeyCRSParanoia:
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 4 {
			return "engine.crs.paranoia 只能是 1~4"
		}
	case runtime.KeyCRSPrescreen, runtime.KeyCRSSkipStatic, runtime.KeyCRSBodyTextOnly, runtime.KeyCRSSafeDataURI:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyOIDCEnabled, runtime.KeyOIDCAutoCreate:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyOIDCRole:
		if value != "admin" && value != "viewer" && value != "demo" {
			return key + " 只能是 admin/viewer/demo（建议 viewer，admin 不会自动授予）"
		}
	case runtime.KeyOIDCIssuer:
		if value != "" && !strings.HasPrefix(value, "https://") {
			return key + " 必须是 https:// 开头的 issuer 地址"
		}
	case runtime.KeyOIDCRedirectURL:
		if value != "" && !strings.HasPrefix(value, "https://") && !strings.HasPrefix(value, "http://") {
			return key + " 必须以 https:// 或 http:// 开头"
		}
	case runtime.KeyCRSExcludePaths:
		if len(value) > 2000 {
			return key + " 过长（上限 2000 字符）"
		}
		for _, p := range strings.Split(value, ",") {
			p = strings.TrimSpace(p)
			if p != "" && !strings.HasPrefix(p, "/") {
				return key + " 的路径必须以 / 开头: " + p
			}
		}
	case runtime.KeyCRSRemoveRanges:
		for _, p := range strings.Split(value, ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if len(p) != 3 {
				return key + " 只支持 3 位号段前缀（如 920）: " + p
			}
			n, err := strconv.Atoi(p)
			if err != nil || n < 910 || n > 949 {
				return key + " 只接受 910~949 号段: " + p
			}
		}
	case runtime.KeyAutoBan:
		if value != "true" && value != "false" {
			return "guard.auto_ban 只能是 true/false"
		}
	case runtime.KeyChallengeReferer:
		if value != "true" && value != "false" {
			return "guard.challenge_referer 只能是 true/false"
		}
	case runtime.KeyChallBehavior:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyCaptchaProvider:
		if value != "none" && value != "turnstile" && value != "hcaptcha" {
			return "guard.captcha.provider 只能是 none/turnstile/hcaptcha"
		}
	case runtime.KeyCaptchaSiteKey, runtime.KeyCaptchaSecretKey:
		if len(value) > 256 {
			return key + " 过长（上限 256 字符）"
		}
	case runtime.KeyChallEnvCheck:
		if value != "true" && value != "false" {
			return key + " 只能是 true/false"
		}
	case runtime.KeyChallMinElapsed:
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 30000 {
			return key + " 必须是 0~30000 毫秒（0=关闭耗时校验）"
		}
	case runtime.KeyChallengeRefererAllow:
		if len(value) > 2000 {
			return "guard.challenge_referer_allow 过长（上限 2000 字符）"
		}
	case runtime.KeyIntelBanOnHit, runtime.KeyNotifyEnabled, runtime.KeyNotifyWebhookEnabled,
		runtime.KeyLibiEnabled, runtime.KeyRespFilterEnabled, runtime.KeyDProtEnabled, runtime.KeyDProtChallenge,
		runtime.KeyDecodeEnabled, runtime.KeyTamperEnabled:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyTamperMode:
		if value != "observe" && value != "block" {
			return "tamper.mode 只能是 observe 或 block"
		}
	case runtime.KeyTamperPaths:
		count := 0
		for _, e := range strings.Split(value, ",") {
			e = strings.TrimSpace(e)
			if e == "" {
				continue
			}
			if !strings.HasPrefix(e, "/") {
				return "tamper.paths 的路径必须以 / 开头: " + e
			}
			if len(e) > 255 {
				return "tamper.paths 单条路径过长（上限 255 字符）"
			}
			count++
		}
		if count > tamper.MaxPaths {
			return fmt.Sprintf("tamper.paths 最多 %d 条路径", tamper.MaxPaths)
		}
	case runtime.KeyIntelBanTTL:
		n, err := strconv.Atoi(value)
		if err != nil || n < 60 || n > 604800 {
			return "intel.ban_ttl 必须是 60~604800 秒"
		}
	case runtime.KeyNotifyPort:
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 || n > 65535 {
			return "notify.email.port 必须是 1~65535"
		}
	case runtime.KeyNotifyTLS:
		if value != "none" && value != "starttls" && value != "ssl" {
			return "notify.email.tls 只能是 none / starttls / ssl"
		}
	case runtime.KeyNotifyMinScore, runtime.KeyNotifyWindow, runtime.KeyNotifyCooldown:
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return key + " 必须是非负整数"
		}
	case runtime.KeyBotEnabled, runtime.KeyBotVerifyRDNS, runtime.KeyCacheEnabled,
		runtime.KeyCacheCompress, runtime.KeyCacheBrotli, runtime.KeyCacheWebP:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyBotAction:
		switch value {
		case "allow", "log", "challenge", "block", "ban":
		default:
			return "bot.action 只能是 allow/log/challenge/block/ban"
		}
	case runtime.KeyBotScoreThreshold, runtime.KeyBotWindow, runtime.KeyBotCacheTTL,
		runtime.KeyCacheMaxBytes, runtime.KeyCacheMaxObject, runtime.KeyCacheDefaultTTL,
		runtime.KeyCacheCompressMin, runtime.KeyUpstreamHealth, runtime.KeyNodeHeartbeatTTL,
		runtime.KeyRespFilterMaxBytes, runtime.KeyDProtMaxBytes,
		runtime.KeyDecodeBytes, runtime.KeyTamperMaxBytes:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < 0 {
			return key + " 必须是非负整数"
		}
	case runtime.KeyNodeAgentToken:
		if len(value) > 128 {
			return "node.agent_token 长度不能超过 128 字符"
		}

	// ---- 引擎加固与 libinjection 语义检测通道 ----
	case runtime.KeyEngineTimeoutMS:
		n, err := strconv.Atoi(value)
		if err != nil || n < 100 || n > 10000 {
			return "engine.timeout_ms 必须是 100~10000 毫秒"
		}
	case runtime.KeyEngineFailMode:
		if value != "open" && value != "closed" {
			return "engine.fail_mode 只能是 open 或 closed"
		}
	case runtime.KeyDecodeDepth:
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 3 {
			return "engine.decode.max_depth 必须是 1~3"
		}
	case runtime.KeyLibiSQLiScore, runtime.KeyLibiXSSScore:
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 || n > 1000 {
			return key + " 必须是 1~1000 的整数"
		}
	case runtime.KeySemEnabled, runtime.KeyPluginEnabled:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeySemCmdiScore, runtime.KeySemRCEScore, runtime.KeySemSSRFScore,
		runtime.KeySemXXEScore, runtime.KeySemSSTIScore, runtime.KeySemExprScore, runtime.KeySemDeserScore,
		runtime.KeySemTraverScore, runtime.KeySemLFIScore, runtime.KeySemNoSQLiScore, runtime.KeySemLDAPiScore,
		runtime.KeySemXPathScore, runtime.KeySemCRLFScore, runtime.KeySemOpenRedirectScore, runtime.KeySemPrototypeScore,
		runtime.KeySemSmuggScore, runtime.KeySemWebshellScore, runtime.KeySemGraphQLiScore, runtime.KeySemPromptScore,
		runtime.KeySemXSLTScore, runtime.KeySemSSIScore, runtime.KeySemCSVIScore, runtime.KeySemJNDIScore,
		runtime.KeySemJWTScore, runtime.KeySemShellshkScore, runtime.KeySemClassloadScore, runtime.KeySemRFIScore,
		runtime.KeySemXQueryScore, runtime.KeySemHttpoxyScore:
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 1000 {
			return key + " 必须是 0~1000 的整数（0=禁用该类别）"
		}

	// ---- 响应敏感信息过滤 ----
	case runtime.KeyRespFilterMode:
		if value != "observe" && value != "mask" {
			return "respfilter.mode 只能是 observe 或 mask"
		}
	case runtime.KeyRespFilterExclude, runtime.KeyDProtExclude:
		if len(value) > 2000 {
			return key + " 过长（上限 2000 字符）"
		}
	case runtime.KeyRespFilterCats:
		for _, c := range strings.Split(value, ",") {
			c = strings.TrimSpace(c)
			if c == "" {
				continue
			}
			valid := false
			for _, known := range respfilter.KnownCategories() {
				if c == known {
					valid = true
					break
				}
			}
			if !valid {
				return "respfilter.categories 含未知类别: " + c
			}
		}

	// ---- ACME 证书自动签发 ----
	case runtime.KeyACMEDirectory:
		if value != "" && !strings.HasPrefix(value, "https://") {
			return "acme.directory_url 必须是 https:// 开头的 ACME 目录地址"
		}
	case runtime.KeyACMEEmail:
		if len(value) > 128 {
			return "acme.email 长度不能超过 128 字符"
		}

	// ---- webhook 告警渠道 ----
	case runtime.KeyNotifyFeishuURL, runtime.KeyNotifyDingURL, runtime.KeyNotifyWecomURL, runtime.KeyNotifyGenericURL:
		if value != "" && !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
			return key + " 必须是 http(s):// 开头的机器人地址"
		}
		if len(value) > 512 {
			return key + " 过长（上限 512 字符）"
		}
	case runtime.KeyNotifyFeishuSecret, runtime.KeyNotifyDingSecret:
		if len(value) > 128 {
			return key + " 长度不能超过 128 字符"
		}

	// ---- JA4 指纹 ----
	case runtime.KeyJA4Enabled, runtime.KeyJA4BlockBuiltin:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyJA4Blocklist:
		for _, fp := range strings.Split(value, ",") {
			fp = strings.TrimSpace(fp)
			if fp == "" {
				continue
			}
			// 指纹形如 t13d1516h2_8daaf6152771_e5627efa2ab1
			parts := strings.Split(fp, "_")
			if len(parts) != 3 || len(parts[0]) != 10 || len(parts[1]) != 12 || len(parts[2]) != 12 {
				return "指纹格式应为 t13d1516h2_8daaf6152771_e5627efa2ab1: " + fp
			}
		}
		if len(value) > 2000 {
			return key + " 过长（上限 2000 字符）"
		}

	// ---- 请求防重放 ----
	case runtime.KeyReplayEnabled:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyReplayWindow:
		n, err := strconv.Atoi(value)
		if err != nil || n < 10 || n > 86400 {
			return key + " 必须是 10~86400 秒"
		}
	case runtime.KeyReplayHeader:
		if len(value) > 64 || strings.ContainsAny(value, " \t\r\n") {
			return key + " 必须是不含空白的合法请求头名（≤64 字符）"
		}

	// ---- 等候室 ----
	case runtime.KeyWaitEnabled:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyWaitMax:
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 1000000 {
			return key + " 必须是 1~1000000"
		}
	case runtime.KeyWaitTimeout, runtime.KeyWaitInterval:
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 120000 {
			return key + " 必须是 0~120000"
		}

	// ---- 日志外发 ----
	case runtime.KeyLogShipEnabled, runtime.KeyLogShipSyslogEnabled, runtime.KeyLogShipKafkaEnabled:
		if value != "true" && value != "false" {
			return key + " 只能是 true 或 false"
		}
	case runtime.KeyLogShipMinAction:
		if value != "all" && value != "log" && value != "block" {
			return key + " 只能是 all / log / block"
		}
	case runtime.KeyLogShipSyslogAddr:
		if value != "" && !strings.Contains(value, ":") {
			return key + " 必须是 host:port 形式"
		}
		if len(value) > 255 {
			return key + " 过长（上限 255 字符）"
		}
	case runtime.KeyLogShipSyslogProto:
		if value != "udp" && value != "tcp" && value != "tls" {
			return key + " 只能是 udp / tcp / tls"
		}
	case runtime.KeyLogShipSyslogFacility:
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 23 {
			return key + " 必须是 0~23"
		}
	case runtime.KeyLogShipSyslogHostname:
		if len(value) > 255 {
			return key + " 过长（上限 255 字符）"
		}
	case runtime.KeyLogShipKafkaBrokers:
		for _, b := range strings.Split(value, ",") {
			b = strings.TrimSpace(b)
			if b != "" && !strings.Contains(b, ":") {
				return key + " 每项必须是 host:port: " + b
			}
		}
		if len(value) > 2000 {
			return key + " 过长（上限 2000 字符）"
		}
	case runtime.KeyLogShipKafkaTopic:
		if len(value) > 255 {
			return key + " 过长（上限 255 字符）"
		}
	case runtime.KeyLogShipQueueSize:
		n, err := strconv.Atoi(value)
		if err != nil || n < 16 || n > 1000000 {
			return key + " 必须是 16~1000000"
		}

	// ---- 挑战降级链与验证码 ----
	case runtime.KeyChallChain:
		for _, p := range strings.Split(value, ",") {
			switch strings.TrimSpace(strings.ToLower(p)) {
			case "pow", "captcha", "ban", "":
			default:
				return key + " 只支持 pow/captcha/ban 的组合: " + p
			}
		}
		if len(value) > 64 {
			return key + " 过长（上限 64 字符）"
		}
	case runtime.KeyCaptchaFailThreshold:
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 100 {
			return key + " 必须是 1~100"
		}
	case runtime.KeyCaptchaFailWindow:
		n, err := strconv.Atoi(value)
		if err != nil || n < 60 || n > 86400 {
			return key + " 必须是 60~86400 秒"
		}
	}
	return ""
}

// SettingsReload 手动触发配置全量重载，把数据库中的最新设置刷进运行时。
// 参数 c：Gin 上下文，无请求体。
// 返回：成功返回 200 与引擎信息、当前模式、已加载站点数；失败返回 500（旧配置继续生效）。
// 路由：POST /api/settings/reload（要求 settings:write 权限）。
func (s *Server) SettingsReload(c *gin.Context) {
	if err := s.reloadRuntime(c); err != nil {
		response.Internal(c, "重载失败，已保留旧配置: "+err.Error())
		return
	}
	response.OK(c, gin.H{
		"engine": s.RT.Engine.Info(),
		"mode":   s.RT.Engine.Mode(),
		"sites":  s.RT.Router().Count(),
	})
}

// SettingsVersions 分页返回配置变更历史（每次保存设置都会生成一份快照）。
// 参数 c：Gin 上下文，查询参数 current/size 由 pageParams 解析。
// 返回：按版本号倒序的分页列表，含操作者、备注与完整快照。
// 路由：GET /api/settings/versions。
func (s *Server) SettingsVersions(c *gin.Context) {
	current, size := pageParams(c)
	var total int64
	if err := s.Store.Gorm().Model(&model.ConfigVersion{}).Count(&total).Error; err != nil {
		s.failDB(c, err)
		return
	}
	var rows []model.ConfigVersion
	if err := s.Store.Gorm().Order("version DESC").
		Offset((current - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		s.failDB(c, err)
		return
	}
	list := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		list = append(list, gin.H{
			"version":   r.Version,
			"operator":  r.Operator,
			"remark":    r.Remark,
			"createdAt": r.CreatedAt,
			"snapshot":  r.Snapshot,
		})
	}
	response.OK(c, response.NewPage(list, current, size, total))
}

// SettingsRollback 把设置整体回滚到指定历史版本，再触发一次全量重载。
// 参数 c：Gin 上下文，请求体为 {"version": 目标版本号}。
// 返回：成功返回 200 与回滚目标版本及最新设置；版本不存在返回 404，快照解析失败返回 500。
// 路由：POST /api/settings/rollback（要求 settings:write 权限）。
func (s *Server) SettingsRollback(c *gin.Context) {
	var in struct {
		Version int `json:"version" binding:"required"` // 目标配置版本号，必填
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "version 必填")
		return
	}
	var row model.ConfigVersion
	if err := s.Store.Gorm().Where("version = ?", in.Version).First(&row).Error; err != nil {
		response.NotFound(c, "配置版本不存在")
		return
	}
	var snapshot map[string]string
	if err := json.Unmarshal([]byte(row.Snapshot), &snapshot); err != nil {
		response.Internal(c, "快照解析失败")
		return
	}
	for k, v := range snapshot {
		if _, ok := allowedSettingKeys[k]; !ok {
			continue
		}
		if err := s.touchSettings(k, v, c.GetString(middleware.CtxUserName)); err != nil {
			s.failDB(c, err)
			return
		}
	}
	if err := s.reloadRuntime(c); err != nil {
		response.Internal(c, "回滚后重载失败: "+err.Error())
		return
	}
	c.Set(middleware.CtxAuditObj, "settings")
	response.OK(c, gin.H{"rolledBackTo": in.Version, "settings": s.RT.Settings()})
}

// AuditList 分页查询审计日志，支持按时间段与操作者/动作/对象过滤。
// 参数 c：Gin 上下文，查询参数：current/size（分页）、from/to（毫秒时间戳区间）、
// operator（模糊匹配）、action 与 object（精确匹配）。
// 返回：按 id 倒序的分页列表，含变更前后值（before/after）与执行结果。
// 路由：GET /api/audit。
func (s *Server) AuditList(c *gin.Context) {
	current, size := pageParams(c)
	from, to, _ := parseRange(c)

	q := s.Store.Gorm().Model(&model.AuditLog{}).
		Where("ts >= ? AND ts <= ?", from, to)
	if op := strings.TrimSpace(c.Query("operator")); op != "" {
		q = q.Where("operator LIKE ?", "%"+op+"%")
	}
	if act := c.Query("action"); act != "" {
		q = q.Where("action = ?", act)
	}
	if obj := c.Query("object"); obj != "" {
		q = q.Where("object = ?", obj)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		s.failDB(c, err)
		return
	}
	var rows []model.AuditLog
	if err := q.Order("id DESC").Offset((current - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		s.failDB(c, err)
		return
	}
	list := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		list = append(list, gin.H{
			"id": r.ID, "ts": r.TS, "operator": r.Operator, "clientIp": r.ClientIP,
			"action": r.Action, "object": r.Object, "objectId": r.ObjectID,
			"before": r.Before, "after": r.After, "result": r.Result,
		})
	}
	response.OK(c, response.NewPage(list, current, size, total))
}
