// Package plugin 实现运行时插件系统：受限 Lua 脚本在事件落库后异步执行。
//
// 设计红线：
//   - 永不进入数据面热路径：Offer 只做非阻塞入队，队列满直接丢弃并计数；
//   - 沙箱执行：无 os/io/require/loadfile，单次执行有超时（context 取消 VM）；
//   - 能力白名单：log / ban / http 三类权限，http 另有主机白名单 + 私网拦截；
//   - 全量可观测：运行/错误/封禁计数、最近日志环形缓冲、Prometheus 指标。
//
// 插件脚本契约：脚本在每次事件到达时执行一次（过程式，无需定义函数），
// 全局变量 event 提供事件字段，全局表 waf 提供受控能力（见 lua.go）。
package plugin

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"gowaf/internal/metrics"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// 权限名。
const (
	PermLog  = "log"
	PermBan  = "ban"
	PermHTTP = "http"
)

// DefaultTimeoutMS 单次插件执行的默认超时（毫秒）。
const DefaultTimeoutMS = 300

// MaxTimeoutMS 单次插件执行的超时上限（毫秒）。
const MaxTimeoutMS = 2000

// eventQueueSize 插件事件队列容量（满则丢弃，不阻塞数据面）。
const eventQueueSize = 1024

// maxLogEntries 环形日志缓冲容量。
const maxLogEntries = 500

// Deps 插件可调用的宿主能力（由 app 装配层注入，避免包间循环依赖）。
type Deps struct {
	// Ban 写入封禁：site 为空表示全局封禁；ttlSec<=0 表示永久。返回错误表示被拒绝
	// （如白名单 IP、非法 IP）。
	Ban func(ip, site, reason string, ttlSec int64) error
	// Unban 解除封禁（可选，nil 时 unban 返回权限/能力不可用）。
	Unban func(ip string) error
}

// LogEntry 插件日志条目。
type LogEntry struct {
	Time     int64  `json:"time"`
	PluginID uint   `json:"pluginId"`
	Plugin   string `json:"plugin"`
	Level    string `json:"level"`
	Message  string `json:"message"`
}

// Stat 插件运行统计（内存实时值，落库为周期性快照）。
type Stat struct {
	Runs      int64  `json:"runs"`
	Errors    int64  `json:"errors"`
	Bans      int64  `json:"bans"`
	LastRunAt int64  `json:"lastRunAt"`
	LastError string `json:"lastError"`
}

type compiled struct {
	row   model.Plugin
	perms map[string]bool
	hosts []string
}

// Manager 插件管理器：持有已启用插件快照、事件队列与工作协程。
type Manager struct {
	st   *store.Store
	deps Deps

	mu      sync.RWMutex
	plugins []*compiled

	ch       chan model.Event
	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	logsMu sync.Mutex
	logs   []LogEntry

	statsMu sync.Mutex
	stats   map[uint]*Stat
	dirty   map[uint]bool

	kv      *kvStore
	dropped atomic.Int64
}

// New 创建插件管理器（不启动协程，不加载插件）。
func New(st *store.Store, deps Deps) *Manager {
	if deps.Ban == nil {
		deps.Ban = func(ip, site, reason string, ttlSec int64) error {
			return errCapability("ban 能力未装配")
		}
	}
	return &Manager{
		st:    st,
		deps:  deps,
		ch:    make(chan model.Event, eventQueueSize),
		stop:  make(chan struct{}),
		stats: map[uint]*Stat{},
		dirty: map[uint]bool{},
		kv:    newKV(),
	}
}

// Start 启动工作协程与统计落库循环（幂等，需先 Reload）。
func (m *Manager) Start() {
	if m == nil {
		return
	}
	for i := 0; i < 2; i++ {
		m.wg.Add(1)
		go m.worker()
	}
	m.wg.Add(1)
	go m.flushLoop()
}

// Stop 停止接收事件并等待协程退出（退出前落库统计）。
func (m *Manager) Stop() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() {
		close(m.stop)
		close(m.ch)
	})
	m.wg.Wait()
	m.flushStats()
}

// Reload 从数据库加载启用的插件并校验脚本语法；快照整体替换。
// 返回 error：数据库错误（单条脚本语法错误只记录到插件 LastError，不阻断其余插件）。
func (m *Manager) Reload() error {
	if m == nil || m.st == nil {
		return nil
	}
	var rows []model.Plugin
	if err := m.st.Gorm().Where("enabled = 1").Order("id ASC").Find(&rows).Error; err != nil {
		return err
	}
	list := make([]*compiled, 0, len(rows))
	for _, row := range rows {
		if err := validateScript(row.Script); err != nil {
			m.recordError(row.ID, row.Name, "脚本语法错误: "+err.Error())
			continue
		}
		list = append(list, &compiled{
			row:   row,
			perms: parsePerms(row.Permissions),
			hosts: splitCSV(row.HTTPHosts),
		})
	}
	m.mu.Lock()
	m.plugins = list
	m.mu.Unlock()
	return nil
}

// Offer 非阻塞投递一条落库事件（由数据面事件回调调用）。
// 队列满时丢弃并计数——插件是旁路增强，绝不反压数据面。
func (m *Manager) Offer(ev model.Event) {
	if m == nil {
		return
	}
	select {
	case m.ch <- ev:
	default:
		m.dropped.Add(1)
		metrics.PluginDroppedTotal.Inc()
	}
}

// EnabledCount 返回当前启用的插件数量。
func (m *Manager) EnabledCount() int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.plugins)
}

// Stats 返回指定插件的实时统计（不存在时返回零值）。
func (m *Manager) Stats(id uint) Stat {
	if m == nil {
		return Stat{}
	}
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	if s := m.stats[id]; s != nil {
		return *s
	}
	return Stat{}
}

// StatsAll 返回全部插件的实时统计副本。
func (m *Manager) StatsAll() map[uint]Stat {
	out := map[uint]Stat{}
	if m == nil {
		return out
	}
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	for id, s := range m.stats {
		out[id] = *s
	}
	return out
}

// Logs 返回最近 limit 条插件日志（新→旧）。
func (m *Manager) Logs(limit int) []LogEntry {
	if m == nil {
		return nil
	}
	if limit <= 0 || limit > maxLogEntries {
		limit = 200
	}
	m.logsMu.Lock()
	defer m.logsMu.Unlock()
	n := len(m.logs)
	if n > limit {
		n = limit
	}
	out := make([]LogEntry, 0, n)
	for i := len(m.logs) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, m.logs[i])
	}
	return out
}

// worker 消费事件队列，逐插件执行。
func (m *Manager) worker() {
	defer m.wg.Done()
	for ev := range m.ch {
		m.handleEvent(ev)
	}
}

func (m *Manager) handleEvent(ev model.Event) {
	m.mu.RLock()
	list := m.plugins
	m.mu.RUnlock()
	if len(list) == 0 {
		return
	}
	now := time.Now().UnixMilli()
	for _, p := range list {
		timeout := p.row.TimeoutMS
		if timeout < 50 || timeout > MaxTimeoutMS {
			timeout = DefaultTimeoutMS
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Millisecond)
		res := runScript(ctx, p, ev, m.deps, m.kv)
		cancel()
		m.afterRun(p.row, res, now)
	}
}

func (m *Manager) afterRun(row model.Plugin, res runResult, now int64) {
	m.statsMu.Lock()
	st := m.stats[row.ID]
	if st == nil {
		st = &Stat{}
		m.stats[row.ID] = st
	}
	st.Runs++
	st.LastRunAt = now
	if res.err != nil {
		st.Errors++
		st.LastError = truncate(res.err.Error(), 500)
	} else {
		st.LastError = ""
	}
	st.Bans += int64(res.bans)
	m.dirty[row.ID] = true
	m.statsMu.Unlock()

	metrics.PluginRunsTotal.WithLabelValues(row.Name).Inc()
	if res.err != nil {
		metrics.PluginErrorsTotal.WithLabelValues(row.Name).Inc()
	}
	if res.bans > 0 {
		metrics.PluginBansTotal.WithLabelValues(row.Name).Add(float64(res.bans))
	}
	if len(res.logs) > 0 {
		m.logsMu.Lock()
		for _, l := range res.logs {
			l.PluginID = row.ID
			l.Plugin = row.Name
			l.Time = now
			m.logs = append(m.logs, l)
		}
		if len(m.logs) > maxLogEntries {
			m.logs = m.logs[len(m.logs)-maxLogEntries:]
		}
		m.logsMu.Unlock()
	}
}

// recordError 把执行期错误写入插件行（语法错误等加载期问题）。
func (m *Manager) recordError(id uint, name, msg string) {
	log.Printf("[plugin] 插件 %s(id=%d) 加载失败: %s", name, id, msg)
	if m.st == nil || id == 0 {
		return
	}
	_ = m.st.Gorm().Model(&model.Plugin{}).Where("id = ?", id).
		Updates(map[string]any{"last_error": truncate(msg, 500), "error_count": gorm.Expr("error_count + 1")}).Error
}

// flushLoop 每 5 秒把内存统计落库一次。
func (m *Manager) flushLoop() {
	defer m.wg.Done()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-t.C:
			m.flushStats()
		}
	}
}

func (m *Manager) flushStats() {
	if m == nil || m.st == nil {
		return
	}
	m.statsMu.Lock()
	if len(m.dirty) == 0 {
		m.statsMu.Unlock()
		return
	}
	ids := make([]uint, 0, len(m.dirty))
	snap := make(map[uint]Stat, len(m.dirty))
	for id := range m.dirty {
		ids = append(ids, id)
		if s := m.stats[id]; s != nil {
			snap[id] = *s
		}
		delete(m.dirty, id)
	}
	m.statsMu.Unlock()
	for _, id := range ids {
		s := snap[id]
		_ = m.st.Gorm().Model(&model.Plugin{}).Where("id = ?", id).Updates(map[string]any{
			"run_count":   s.Runs,
			"error_count": s.Errors,
			"ban_count":   s.Bans,
			"last_error":  s.LastError,
			"last_run_at": s.LastRunAt,
		}).Error
	}
}

// parsePerms 解析权限串（逗号分隔，未知项忽略；缺省仅 log）。
func parsePerms(s string) map[string]bool {
	out := map[string]bool{}
	for _, p := range splitCSV(strings.ToLower(s)) {
		switch p {
		case PermLog, PermBan, PermHTTP:
			out[p] = true
		}
	}
	if len(out) == 0 {
		out[PermLog] = true
	}
	return out
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ParseEventCategories 解析事件里的 JSON 数组字段（categories/rule_ids）。
func ParseEventCategories(raw string) []string {
	var out []string
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
