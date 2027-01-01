package llm

import (
	"testing"
	"time"
)

func TestBreakerTripsAndRecovers(t *testing.T) {
	b := NewBreaker(BreakerConfig{Window: time.Minute, Cooldown: 50 * time.Millisecond, MinFails: 3, FailRatio: 0.5})
	b.Record(true)
	b.Record(false)
	b.Record(false)
	if b.Open() {
		t.Fatal("不足阈值不应熔断")
	}
	b.Record(false)
	if !b.Open() {
		t.Fatal("3/4 失败率过半应熔断")
	}
	if b.Allow() {
		t.Fatal("熔断期间应拒绝")
	}
	time.Sleep(60 * time.Millisecond)
	if !b.Allow() {
		t.Fatal("冷却结束应半开放行")
	}
	b.Record(true)
	b.Record(true)
	b.Record(true)
	if b.Open() {
		t.Fatal("全成功不应熔断")
	}
}
