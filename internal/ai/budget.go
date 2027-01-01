package ai

import (
	"sync"
	"time"
)

// Budget 进程内预算闸：日 token 用量、日/小时自动封禁次数。
// 计数为内存态（重启归零），落库口径见 ai_usage_daily 与 bans 表。
type Budget struct {
	mu        sync.Mutex
	day       string            // 当前统计日 YYYY-MM-DD
	tokensIn  int64             // 当日累计输入 token
	tokensOut int64             // 当日累计输出 token
	bansDay   int64             // 当日自动封禁次数
	bansDayKey string           // bansDay 所属日期
	bansHour  int64             // 当前小时自动封禁次数
	bansHourKey string          // bansHour 所属小时
	maxTokens int64             // 日 token 上限（0=不限）
	maxBansDay int64            // 日封禁上限
	maxBansHour int64           // 小时封禁上限
}

// NewBudget 构造预算闸。
func NewBudget(maxTokens, maxBansDay, maxBansHour int64) *Budget {
	return &Budget{day: today(), maxTokens: maxTokens, maxBansDay: maxBansDay, maxBansHour: maxBansHour, bansDayKey: today(), bansHourKey: hourKey()}
}

// SetLimits 更新上限（设置保存后调用）。
func (b *Budget) SetLimits(maxTokens, maxBansDay, maxBansHour int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.maxTokens, b.maxBansDay, b.maxBansHour = maxTokens, maxBansDay, maxBansHour
}

// AllowTokens 报告当日预算是否还允许一次调用（0=不限；已超限返回 false）。
func (b *Budget) AllowTokens() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollDay()
	if b.maxTokens <= 0 {
		return true
	}
	return b.tokensIn+b.tokensOut < b.maxTokens
}

// AddTokens 累计一次调用的 token 用量。
func (b *Budget) AddTokens(in, out int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollDay()
	b.tokensIn += in
	b.tokensOut += out
}

// AllowBan 报告当前是否允许一次自动封禁（日/小时双闸）。
func (b *Budget) AllowBan() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollDay()
	rollHour(b)
	if b.maxBansDay > 0 && b.bansDay >= b.maxBansDay {
		return false
	}
	if b.maxBansHour > 0 && b.bansHour >= b.maxBansHour {
		return false
	}
	return true
}

// AddBan 记一次自动封禁。
func (b *Budget) AddBan() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rollDay()
	rollHour(b)
	b.bansDay++
	b.bansHour++
}

// rollDay 跨日重置日计数。
func (b *Budget) rollDay() {
	t := today()
	if t != b.day {
		b.day = t
		b.tokensIn, b.tokensOut = 0, 0
	}
	if t != b.bansDayKey {
		b.bansDayKey = t
		b.bansDay = 0
	}
}

// rollHour 跨小时重置小时计数。
func rollHour(b *Budget) {
	h := hourKey()
	if h != b.bansHourKey {
		b.bansHourKey = h
		b.bansHour = 0
	}
}

func today() string { return time.Now().Format("2006-01-02") }

func hourKey() string { return time.Now().Format("2006-01-02-15") }
