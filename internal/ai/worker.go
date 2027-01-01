package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"

	"gowaf/internal/guard"
	"gowaf/internal/metrics"
	"gowaf/internal/store/model"
	"gowaf/internal/waftools"
)

// parseIP 解析 IP 字面量（guard.ParseIP 别名，统一 netip 语义）。
func parseIP(s string) (netip.Addr, bool) { return guard.ParseIP(s) }

// ===== 异常候选探测（第一层，确定性信号）=====

// evEntry 窗口内的事件条目。
type evEntry struct {
	id      uint
	ts      int64
	path    string
	status  int
	action  string
	score   int
	ruleIDs []string
	ua      string
}

// ipWin 单 IP 的滑动窗口（5 分钟）。
type ipWin struct {
	events []evEntry
}

// candidate 候选：触发信号与代表事件。
type candidate struct {
	IP      string
	Site    string
	Signal  string
	EventID uint
	At      int64
}

// Anomaly 候选探测器：数据面旁路，纯内存窗口，微秒级。
type Anomaly struct {
	s         *Service // 反向引用：读取引擎阈值
	mu        sync.Mutex
	wins      map[string]*ipWin
	cooldown  map[string]int64 // ip -> 上次候选毫秒
	queue     chan model.Event
	cands     chan candidate
	pruneAt   int64
}

// 窗口与冷却参数。
const (
	windowMS      = int64(5 * 60 * 1000) // 窗口 5 分钟
	cooldownMS    = int64(10 * 60 * 1000) // 同 IP 候选冷却 10 分钟
	queueCap      = 4096
	candCap       = 64
)

// NewAnomaly 构造探测器。
func NewAnomaly(s *Service) *Anomaly {
	return &Anomaly{
		s: s,
		wins: map[string]*ipWin{}, cooldown: map[string]int64{},
		queue: make(chan model.Event, queueCap),
		cands: make(chan candidate, candCap),
	}
}

// Offer 非阻塞投递（数据面热路径调用，绝不阻塞）。
func (a *Anomaly) Offer(ev model.Event) {
	select {
	case a.queue <- ev:
	default:
		// 队列满：丢弃并计数，AI 层过载绝不反压数据面
	}
}

// ingest 归档事件并评估信号；触发时产出候选（含冷却）。
func (a *Anomaly) ingest(ev model.Event) {
	// 排除自身管理面来源没有意义：控制台事件 client_ip 是管理员
	if ev.ClientIP == "" {
		return
	}
	a.mu.Lock()
	w, ok := a.wins[ev.ClientIP]
	if !ok {
		w = &ipWin{}
		a.wins[ev.ClientIP] = w
	}
	now := nowMS()
	w.events = append(w.events, evEntry{
		id: ev.ID, ts: ev.TS, path: ev.Path, status: ev.Status, action: ev.Action,
		score: ev.Score, ruleIDs: model.ParseStrings(ev.RuleIDs), ua: ev.UA,
	})
	// 周期性清理：每 10 分钟扫一次全表剪枝 + 删除空窗口
	if now-a.pruneAt > 10*60*1000 {
		a.pruneAt = now
		for ip, win := range a.wins {
			win.prune(now)
			if len(win.events) == 0 {
				delete(a.wins, ip)
			}
		}
	}
	signal, rep := a.evaluateLocked(ev.ClientIP, w, now)
	if signal == "" {
		a.mu.Unlock()
		return
	}
	if now-a.cooldown[ev.ClientIP] < cooldownMS {
		a.mu.Unlock()
		return
	}
	a.cooldown[ev.ClientIP] = now
	cand := candidate{IP: ev.ClientIP, Site: ev.Site, Signal: signal, EventID: rep, At: now}
	a.mu.Unlock()
	select {
	case a.cands <- cand:
	default:
	}
}

// prune 剪掉窗口外条目。
func (w *ipWin) prune(now int64) {
	keep := w.events[:0]
	for _, e := range w.events {
		if now-e.ts <= windowMS {
			keep = append(keep, e)
		}
	}
	w.events = keep
}

// in90s 统计 90 秒内条目（扫描/暴破窗口取 90s，略宽于 60s 提高召回）。
func (w *ipWin) in90s(now int64) []evEntry {
	var out []evEntry
	for _, e := range w.events {
		if now-e.ts <= 90*1000 {
			out = append(out, e)
		}
	}
	return out
}

// evaluateLocked 返回首个命中的信号与代表事件 ID；调用方持有 a.mu。
func (a *Anomaly) evaluateLocked(ip string, w *ipWin, now int64) (string, uint) {
	recent := w.in90s(now)
	if len(recent) == 0 {
		return "", 0
	}
	// 信号 1：扫描器（90s 内 404 ≥15 且不同路径 ≥10）
	var notFound int
	distinct := map[string]bool{}
	for _, e := range recent {
		if e.status == 404 {
			notFound++
			distinct[e.path] = true
		}
	}
	if notFound >= 15 && len(distinct) >= 10 {
		return "scanner", recent[len(recent)-1].id
	}
	// 信号 2：暴力试探（90s 内 401/403 ≥20）
	var authFail int
	for _, e := range recent {
		if e.status == 401 || e.status == 403 {
			authFail++
		}
	}
	if authFail >= 20 {
		return "bruteforce", recent[len(recent)-1].id
	}
	// 5 分钟窗口信号
	blockScore, challengeScore := a.s.rt.Engine.Scores()
	var gray, semOnly, payload int
	for _, e := range w.events {
		rids := e.ruleIDs
		isSem := len(rids) > 0
		for _, id := range rids {
			if !strings.HasPrefix(id, "sem-") {
				isSem = false
				break
			}
		}
		if e.score >= challengeScore && e.score < blockScore {
			gray++
		}
		if isSem && (e.action == "log" || e.action == "challenge") {
			semOnly++
		}
		if len(rids) == 0 && e.status >= 500 && suspiciousUA(e.ua) {
			payload++
		}
	}
	if gray >= 5 {
		return "gray-repeated", 0
	}
	if semOnly >= 3 {
		return "semantic-only", 0
	}
	if payload >= 10 {
		return "new-payload", 0
	}
	return "", 0
}

// suspiciousUA 报告 UA 是否为常见扫描工具或空。
func suspiciousUA(ua string) bool {
	if strings.TrimSpace(ua) == "" {
		return true
	}
	u := strings.ToLower(ua)
	for _, k := range []string{"sqlmap", "nikto", "nmap", "masscan", "zgrab", "scan", "curl", "python-requests", "go-http"} {
		if strings.Contains(u, k) {
			return true
		}
	}
	return false
}

// ===== Service 侧后台循环 =====

// anomalyLoop 消费事件队列 → 归档窗口 → 产出候选。
func (s *Service) anomalyLoop() {
	defer s.wg.Done()
	for {
		select {
		case <-s.stop:
			return
		case ev := <-s.anomaly.queue:
			s.anomaly.ingest(ev)
		}
	}
}

// candidateLoop 消费候选 → 硬排除 → 评估 → 策略门禁 → 自动封禁。
func (s *Service) candidateLoop() {
	defer s.wg.Done()
	var rateMu sync.Mutex
	var rate []int64 // 最近 1 分钟候选处理时间戳
	for {
		select {
		case <-s.stop:
			return
		case cand := <-s.anomaly.cands:
			rateMu.Lock()
			now := nowMS()
			kept := rate[:0]
			for _, t := range rate {
				if now-t <= 60*1000 {
					kept = append(kept, t)
				}
			}
			rate = kept
			if len(rate) >= 6 { // 每分钟最多 6 次研判
				rateMu.Unlock()
				continue
			}
			rate = append(rate, now)
			rateMu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			s.processCandidate(ctx, cand)
			cancel()
		}
	}
}

// hardExcluded 组合硬排除检查（任何一项命中都不允许自动封禁）。
func (s *Service) hardExcluded(ctx context.Context, ip, site string) bool {
	if HardExcludedIP(ip) {
		return true
	}
	if addr, ok := parseIP(ip); ok {
		if s.rt.IPList().IsWhitelisted(addr, site) || s.rt.IPList().IsWhitelistedAnywhere(addr) {
			return true
		}
	}
	if InCIDRs(ip, s.cfg.Admin.AllowedIPs) {
		return true
	}
	since := nowMS() - 24*3600*1000
	var dismissed int64
	_ = s.store.Gorm().WithContext(ctx).Model(&model.AIAssessment{}).
		Where("ip = ? AND status = ? AND created_at >= ?", ip, "false_positive", since).
		Count(&dismissed).Error
	return dismissed > 0
}

// processCandidate 处理一个候选：评估 → 策略门禁 → 封禁/记录。
func (s *Service) processCandidate(ctx context.Context, cand candidate) {
	if s.rt.SettingBool(KeyAutoBlockKill, false) {
		return
	}
	if !s.rt.SettingBool(KeyAutoBlock, false) || !s.Enabled() {
		return
	}
	if s.hardExcluded(ctx, cand.IP, cand.Site) {
		return
	}
	if !s.budget.AllowBan() {
		return
	}
	// 代表事件：取该 IP 最新一条非 pass 事件（无则最新一条）
	var ev model.Event
	q := s.store.Gorm().WithContext(ctx).Where("client_ip = ?", cand.IP)
	if err := q.Where("action <> ?", "pass").Order("ts DESC").First(&ev).Error; err != nil {
		if err := s.store.Gorm().WithContext(ctx).Where("client_ip = ?", cand.IP).
			Order("ts DESC").First(&ev).Error; err != nil {
			return
		}
	}
	ass, err := s.AssessEvent(ctx, ev, "scheduled")
	if err != nil || ass == nil {
		return
	}
	autonomy := s.rt.Setting(KeyAutonomy, AutonomyLow)
	allow, reason, ttl, scope := AutoBlockGate(autonomy, ass, false)
	if s.hardExcluded(ctx, cand.IP, cand.Site) { // 评估期间状态可能变化，复查
		allow = false
		reason = "命中硬排除清单"
	}
	if !allow {
		_ = reason
		return
	}
	reasonText := fmt.Sprintf("AI 自动封禁：%s 置信度 %.2f（信号 %s，评估 #%d）",
		ass.AttackType, ass.Confidence, cand.Signal, ass.ID)
	banID := s.CreateAIBan(ctx, cand.IP, cand.Site, scope, ttl, reasonText)
	if banID == 0 {
		return
	}
	s.budget.AddBan()
	metrics.AIAutoBansTotal.WithLabelValues(ass.AttackType).Inc()
	detail, _ := json.Marshal(map[string]any{"banId": banID, "signal": cand.Signal})
	_ = s.store.Gorm().Model(&model.AIAssessment{}).Where("id = ?", ass.ID).
		Updates(map[string]any{"status": "applied", "action_detail": string(detail)}).Error
}

// CreateAIBan 以 source=ai 落一条封禁（白名单复查 + 内存表 + 通知）。
// 返回封禁记录 ID（0=失败）。
func (s *Service) CreateAIBan(ctx context.Context, ip, site, scope string, ttlSec int64, reason string) uint {
	if ip == "" || reason == "" {
		return 0
	}
	if addr, ok := parseIP(ip); ok {
		checkSite := site
		if scope != "site" {
			checkSite = ""
		}
		if s.rt.IPList().IsWhitelisted(addr, checkSite) || s.rt.IPList().IsWhitelistedAnywhere(addr) {
			return 0
		}
	}
	if scope == "site" && site == "" {
		scope = "global"
	}
	now := nowMS()
	expires := int64(0)
	if ttlSec > 0 {
		expires = now + ttlSec*1000
	}
	row := model.Ban{
		IP: ip, Reason: model.Compact(reason, 255), Source: "ai", Scope: scope, Site: site,
		HitCount: 1, CreatedAt: now, ExpiresAt: expires,
	}
	if err := s.store.Gorm().WithContext(ctx).Create(&row).Error; err != nil {
		return 0
	}
	s.rt.Bans.Ban(ip, site, expires)
	metrics.BannedGauge.Set(float64(s.rt.Bans.Size()))
	go s.NotifyAIBan(ip, site, row.Reason)
	return row.ID
}

// reviewLoop 周期任务：kill switch 释放、观察期审查、90 天清理。
func (s *Service) reviewLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	lastKill := false
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			kill := s.rt.SettingBool(KeyAutoBlockKill, false)
			if kill && !lastKill {
				s.releaseAIBans(ctx)
			}
			lastKill = kill
			if !kill {
				s.reviewObservations(ctx)
			}
			s.cleanupOld(ctx)
			cancel()
		}
	}
}

// releaseAIBans 释放全部 source=ai 且未解封的封禁（kill switch）。
func (s *Service) releaseAIBans(ctx context.Context) {
	now := nowMS()
	var rows []model.Ban
	if err := s.store.Gorm().WithContext(ctx).
		Where("source = ? AND released_at = 0", "ai").Find(&rows).Error; err != nil {
		return
	}
	for _, r := range rows {
		if err := s.store.Gorm().WithContext(ctx).Model(&model.Ban{}).
			Where("id = ?", r.ID).Update("released_at", now).Error; err != nil {
			continue
		}
		site := ""
		if r.Scope == "site" {
			site = r.Site
		}
		s.rt.Bans.Unban(r.IP, site)
	}
	metrics.BannedGauge.Set(float64(s.rt.Bans.Size()))
}

// reviewObservations 观察期到期审查：无误报且命中过 → 晋级；否则回滚。
func (s *Service) reviewObservations(ctx context.Context) {
	now := nowMS()
	var props []model.AIRuleProposal
	if err := s.store.Gorm().WithContext(ctx).
		Where("status = ? AND observe_until > 0 AND observe_until < ?", "observing", now).
		Find(&props).Error; err != nil {
		return
	}
	for _, p := range props {
		s.reviewProposal(ctx, &p)
	}
}

// cleanupOld 清理 90 天前的消息与工具审计。
func (s *Service) cleanupOld(ctx context.Context) {
	cut := nowMS() - 90*24*3600*1000
	_ = s.store.Gorm().WithContext(ctx).Where("created_at < ?", cut).Delete(&model.AIMessage{}).Error
	_ = s.store.Gorm().WithContext(ctx).Where("created_at < ?", cut).Delete(&model.AIToolCall{}).Error
}

// ===== 小工具 =====

// nowMS 毫秒时间戳（可测试替换点）。
var nowMS = defaultNowMS

func defaultNowMS() int64 { return time.Now().UnixMilli() }

// NowMSForTest 测试替换时间源。
func NowMSForTest(f func() int64) { nowMS = f }

var _ = waftools.RiskLow
