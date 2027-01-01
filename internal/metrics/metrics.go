// Package metrics 集中定义 WAF 的 Prometheus 监控指标。
//
// 各指标在包初始化时通过 promauto 注册到默认 Registry，业务代码
// 直接使用导出变量打点即可，无需关心注册与命名细节。
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"gowaf/internal/cache"
)

// 全局指标集合。命名遵循 Prometheus 惯例：waf_名称_单位；
// promauto 在包加载时自动注册到默认 Registry，进程内只此一份。
var (
	// RequestsTotal 按站点/动作统计的请求总数（Counter）。
	// 标签 site：站点名；action：处理动作（pass/log/block/challenge 等）。
	RequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_requests_total",
		Help: "经 WAF 处理的请求总数",
	}, []string{"site", "action"})

	// RequestDuration 请求端到端处理耗时分布（Histogram，单位秒）。
	// 标签 site：站点名。
	RequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "waf_request_duration_seconds",
		Help:    "请求处理耗时",
		Buckets: []float64{0.001, 0.003, 0.01, 0.03, 0.1, 0.3, 1, 3},
	}, []string{"site"})

	// DetectDuration 仅规则检测阶段的耗时分布（Histogram，单位秒），
	// 不含转发上游等其余环节，无标签。
	DetectDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "waf_detect_duration_seconds",
		Help:    "规则检测耗时",
		Buckets: []float64{0.00005, 0.0001, 0.0003, 0.001, 0.003, 0.01},
	})

	// RuleHits 规则命中次数（Counter）。
	// 标签 rule_id：规则 ID；category：规则分类。
	RuleHits = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_rule_hits_total",
		Help: "规则命中次数",
	}, []string{"rule_id", "category"})

	// BlockedTotal 拦截总数（Counter）。
	// 标签 site：站点名；reason：拦截原因（如 rate_limit）。
	BlockedTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_blocked_total",
		Help: "拦截总数",
	}, []string{"site", "reason"})

	// EventDropped 因事件队列满而被丢弃的日志事件数（Counter），无标签。
	EventDropped = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_event_dropped_total",
		Help: "因队列满而丢弃的事件数",
	})

	// BannedGauge 当前封禁中的 IP 数量（Gauge），由封禁管理器直接 Set。
	BannedGauge = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "waf_banned_ips",
		Help: "当前封禁 IP 数",
	})

	// UpstreamErrors 上游 5xx 与不可达次数（Counter）。
	// 标签 site：站点名。
	UpstreamErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_upstream_errors_total",
		Help: "上游 5xx 与不可达次数",
	}, []string{"site"})

	// DetectErrors 检测引擎降级次数（超时 / panic 被隔离）（Counter）。
	// 标签 engine：引擎名（rules / crs / libi / payload）；reason：timeout / panic。
	DetectErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_detect_errors_total",
		Help: "检测引擎降级（超时或 panic 被隔离）次数",
	}, []string{"engine", "reason"})

	// RespFilterHits 响应敏感信息命中次数（Counter）。
	// 标签 rule_id：响应规则 ID（如 resp-phone）；mode：当前过滤模式（observe/mask）。
	RespFilterHits = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_respfilter_hits_total",
		Help: "响应敏感信息命中次数",
	}, []string{"rule_id", "mode"})

	// DProtectPages 动态防护页面加密次数（Counter），无标签。
	DProtectPages = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_dprotect_pages_total",
		Help: "动态防护加密的 HTML 页面数",
	})

	// TamperHits 防篡改比对结果（Counter）。
	// 标签 site：站点名；outcome：match 一致 / mismatch 不一致（observe） /
	// replaced 不一致且已用基线副本替换（block）。
	TamperHits = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_tamper_hits_total",
		Help: "防篡改完整性比对结果",
	}, []string{"site", "outcome"})

	// PolicyCCBlocks 自定义 CC 规则触发限流次数（Counter），无标签。
	PolicyCCBlocks = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_policy_cc_blocks_total",
		Help: "自定义 CC 规则（rate_limit 动作）触发限流的次数",
	})

	// CRSSkipped CRS 调度闸门旁路次数（Counter）。
	// 标签 reason：static_asset 静态资源 / prescreen 预筛零命中 / excluded_path 路径豁免。
	CRSSkipped = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_crs_skipped_total",
		Help: "CRS 第二引擎被调度闸门旁路的次数（按原因）",
	}, []string{"reason"})

	// ===== v1.7.0 P1 新特性 =====

	// JA4Blocked JA4 恶意指纹拦截次数（Counter），无标签。
	JA4Blocked = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_ja4_blocked_total",
		Help: "JA4 指纹命中黑名单被拦截的次数",
	})

	// ReplayBlocked 请求防重放拦截次数（Counter），无标签。
	ReplayBlocked = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_replay_blocked_total",
		Help: "同 nonce 重放被拦截的次数",
	})

	// CaptchaFailsTotal 验证码答错次数（Counter），无标签。
	CaptchaFailsTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_captcha_fails_total",
		Help: "图形验证码答错次数",
	})

	// CaptchaPassedTotal 验证码通过次数（Counter），无标签。
	CaptchaPassedTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_captcha_passed_total",
		Help: "图形验证码通过次数",
	})

	// WaitRoomRejected 等候室满员拒绝次数（Counter），无标签。
	WaitRoomRejected = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_waitroom_rejected_total",
		Help: "等候室排队超时被拒绝（返回 429 等候页）的次数",
	})

	// WaitRoomActive 等候室当前放行中的并发请求数（Gauge），无标签。
	WaitRoomActive = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "waf_waitroom_active",
		Help: "等候室当前放行到上游的并发请求数",
	})

	// LogShipSent 日志外发成功条数（Counter），无标签。
	LogShipSent = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_logship_sent_total",
		Help: "外发（Syslog/Kafka）成功的事件条数",
	})

	// LogShipDropped 日志外发丢弃条数（Counter），无标签。
	LogShipDropped = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_logship_dropped_total",
		Help: "外发队列满或发送失败丢弃的事件条数",
	})

	// ===== 页面缓存（运维批次）=====

	// CacheHits 页面缓存命中次数（Counter）。标签 site：站点名。
	CacheHits = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_cache_hits_total",
		Help: "页面缓存命中次数",
	}, []string{"site"})

	// CacheMisses 页面缓存未命中次数（Counter）。标签 site：站点名；
	// 仅缓存开关开启时计数。
	CacheMisses = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_cache_misses_total",
		Help: "页面缓存未命中次数",
	}, []string{"site"})

	// CacheEvictions 因容量淘汰的对象数（Counter）。标签 site：被淘汰对象所属站点。
	CacheEvictions = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_cache_evictions_total",
		Help: "页面缓存因容量淘汰的对象数",
	}, []string{"site"})

	// CacheEntries 当前缓存对象数量（Gauge），随清理周期刷新。
	CacheEntries = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "waf_cache_entries",
		Help: "页面缓存当前对象数量",
	})

	// ===== AI 助手（internal/ai）=====

	// AIRequestsTotal AI 厂商请求计数（按服务商/模型）。
	AIRequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_ai_requests_total",
		Help: "AI 厂商请求总数",
	}, []string{"provider", "model"})

	// AIAssessmentsTotal 事件评估计数（按结论/来源）。
	AIAssessmentsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_ai_assessments_total",
		Help: "AI 事件评估总数",
	}, []string{"verdict", "source"})

	// AIAutoBansTotal 自动接管封禁计数（按攻击类别）。
	AIAutoBansTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_ai_auto_bans_total",
		Help: "AI 自动接管封禁总数",
	}, []string{"attack_type"})
)

// CacheObservers 把缓存事件接到 Prometheus 指标的观测回调集合，
// 由装配层一行注入缓存管理器：mgr.SetObservers(metrics.CacheObservers())。
// 回调内只做计数器打点，非阻塞；panic 已由缓存侧兜底。
func CacheObservers() cache.Observers {
	return cache.Observers{
		OnHit:   func(site string) { CacheHits.WithLabelValues(site).Inc() },
		OnMiss:  func(site string) { CacheMisses.WithLabelValues(site).Inc() },
		OnEvict: func(site string, n int64) { CacheEvictions.WithLabelValues(site).Add(float64(n)) },
		OnPurge: func(site string, n int64) {
			if site == "" {
				site = "*"
			}
			CacheEvictions.WithLabelValues(site).Add(float64(n))
		},
		OnStats: func(entries, _ int64) { CacheEntries.Set(float64(entries)) },
	}
}

// —— 运行时插件系统（internal/plugin）——
var (
	// PluginRunsTotal 插件执行次数（Counter）。标签 plugin：插件名。
	PluginRunsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_plugin_runs_total",
		Help: "插件脚本执行次数",
	}, []string{"plugin"})

	// PluginErrorsTotal 插件执行错误次数（Counter，含超时/脚本异常/权限拒绝）。
	PluginErrorsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_plugin_errors_total",
		Help: "插件脚本执行错误次数",
	}, []string{"plugin"})

	// PluginDroppedTotal 因插件事件队列满而丢弃的事件数（Counter）。
	PluginDroppedTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "waf_plugin_dropped_total",
		Help: "因队列满而丢弃的插件事件数",
	})

	// PluginBansTotal 插件发起的封禁次数（Counter）。标签 plugin：插件名。
	PluginBansTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "waf_plugin_bans_total",
		Help: "插件发起的封禁次数",
	}, []string{"plugin"})
)
