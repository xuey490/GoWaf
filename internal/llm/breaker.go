package llm

import (
	"sync"
	"time"
)

// Breaker 单服务商熔断器：滑动窗口内失败次数达到阈值且失败率过半时，
// 冷却一段时间内直接拒绝调用（不消耗 token 预算与重试次数）。
type Breaker struct {
	mu        sync.Mutex
	fails     []time.Time // 窗口内失败时间戳
	success   int         // 窗口内成功次数
	openUntil time.Time   // 熔断截止时刻；零值=闭合

	window      time.Duration // 统计窗口
	cooldown    time.Duration // 熔断时长
	minFails    int           // 触发熔断的最少失败次数
	failRatio   float64       // 触发熔断的最低失败率
}

// BreakerConfig 熔断参数。
type BreakerConfig struct {
	Window    time.Duration // 默认 60s
	Cooldown  time.Duration // 默认 60s
	MinFails  int           // 默认 5
	FailRatio float64       // 默认 0.5
}

// DefaultBreakerConfig 返回默认参数（60s 窗口，≥5 次失败且失败率 >50% → 熔断 60s）。
func DefaultBreakerConfig() BreakerConfig {
	return BreakerConfig{Window: time.Minute, Cooldown: time.Minute, MinFails: 5, FailRatio: 0.5}
}

// NewBreaker 构造熔断器。
func NewBreaker(cfg BreakerConfig) *Breaker {
	if cfg.Window <= 0 {
		cfg.Window = time.Minute
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = time.Minute
	}
	if cfg.MinFails <= 0 {
		cfg.MinFails = 5
	}
	if cfg.FailRatio <= 0 {
		cfg.FailRatio = 0.5
	}
	return &Breaker{window: cfg.Window, cooldown: cfg.Cooldown, minFails: cfg.MinFails, failRatio: cfg.FailRatio}
}

// Allow 报告当前是否允许发起调用（熔断开启期间返回 false）。
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.openUntil.After(now) {
		return false
	}
	return true
}

// Record 记录一次调用结果；失败累计入滑动窗口，达到阈值且失败率过半即熔断。
func (b *Breaker) Record(ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.pruneLocked(now)
	if ok {
		b.success++
		return
	}
	b.fails = append(b.fails, now)
	if len(b.fails) >= b.minFails {
		total := len(b.fails) + b.success
		if float64(len(b.fails))/float64(total) > b.failRatio {
			b.openUntil = now.Add(b.cooldown)
			b.fails = b.fails[:0]
			b.success = 0
		}
	}
}

// pruneLocked 清理窗口外样本并半开复位：熔断到期后回到闭合态。
func (b *Breaker) pruneLocked(now time.Time) {
	if b.openUntil.After(now) {
		return
	}
	if !b.openUntil.IsZero() {
		// 冷却已过：半开，重置计数重新观察
		b.openUntil = time.Time{}
		b.fails = b.fails[:0]
		b.success = 0
		return
	}
	keep := b.fails[:0]
	for _, t := range b.fails {
		if now.Sub(t) <= b.window {
			keep = append(keep, t)
		}
	}
	b.fails = keep
}

// Open 报告熔断是否处于开启状态（观测用）。
func (b *Breaker) Open() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.openUntil.After(time.Now())
}
