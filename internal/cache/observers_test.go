package cache

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// TestObserversHitMiss 命中/未命中回调与站点提取。
func TestObserversHitMiss(t *testing.T) {
	m := NewManager()
	var hits, misses atomic.Int64
	var hitSite, missSite atomic.Value
	m.SetObservers(Observers{
		OnHit:  func(site string) { hits.Add(1); hitSite.Store(site) },
		OnMiss: func(site string) { misses.Add(1); missSite.Store(site) },
	})
	defs := []RuleDef{{Site: "demo", Priority: 1, Kind: "suffix", Pattern: ".html"}}
	m.Reload(defs, Settings{Enabled: true, MaxBytes: 1 << 20, MaxObjectBytes: 1 << 16, DefaultTTL: time.Minute})

	now := time.Now()
	m.Put("demo|demo.com|/a.html", &Entry{Status: 200, Header: http.Header{}, Body: []byte("x")}, time.Minute)
	if _, ok := m.Get("demo|demo.com|/a.html", now.Add(time.Second)); !ok {
		t.Fatal("应命中")
	}
	if hits.Load() != 1 || hitSite.Load().(string) != "demo" {
		t.Fatalf("命中回调不符: hits=%d site=%v", hits.Load(), hitSite.Load())
	}
	if _, ok := m.Get("demo|demo.com|/b.html", now.Add(time.Second)); ok {
		t.Fatal("不应命中")
	}
	if misses.Load() != 1 || missSite.Load().(string) != "demo" {
		t.Fatalf("未命中回调不符: misses=%d site=%v", misses.Load(), missSite.Load())
	}
}

// TestObserversEvictPurgeStats 淘汰/清除/统计回调（分两个管理器：容量语义互斥）。
func TestObserversEvictPurgeStats(t *testing.T) {
	// ① 容量极小 → 每次写入都触发淘汰回调（白盒：store 容量在构造期固定，
	// 默认 DefaultMaxBytes 太大，这里直接换 64 字节的小仓库）
	m1 := &Manager{}
	m1.state.Store(&state{settings: Settings{Enabled: true, MaxBytes: 64, MaxObjectBytes: 1 << 16, DefaultTTL: time.Minute}})
	m1.store = newStore(64)
	var evictN, entries atomic.Int64
	m1.SetObservers(Observers{
		OnEvict: func(_ string, n int64) { evictN.Add(n) },
		OnStats: func(entriesCount, _ int64) { entries.Store(entriesCount) },
	})
	// 注意：不能调 Reload——它会重建默认容量的 store，覆盖上面的白盒小仓库
	m1.Put("s1|h|/1", &Entry{Status: 200, Header: http.Header{}, Body: make([]byte, 256)}, time.Minute)
	m1.Put("s1|h|/2", &Entry{Status: 200, Header: http.Header{}, Body: make([]byte, 256)}, time.Minute)
	if evictN.Load() == 0 {
		t.Fatalf("容量不足时应触发淘汰回调: evict=%d", evictN.Load())
	}
	m1.Cleanup(time.Now())
	if entries.Load() < 0 {
		t.Fatal("统计回调不应为负")
	}

	// ② 正常容量 → 清除回调
	m2 := NewManager()
	var purgeN atomic.Int64
	m2.SetObservers(Observers{
		OnPurge: func(_ string, n int64) { purgeN.Add(n) },
	})
	m2.Reload(nil, Settings{Enabled: true, MaxBytes: 1 << 20, MaxObjectBytes: 1 << 16, DefaultTTL: time.Minute})
	m2.Put("s1|h|/1", &Entry{Status: 200, Header: http.Header{}, Body: []byte("abc")}, time.Minute)
	m2.Put("s2|h|/2", &Entry{Status: 200, Header: http.Header{}, Body: []byte("def")}, time.Minute)
	if n := m2.Purge("s1", ""); n != 1 {
		t.Fatalf("清除数 = %d", n)
	}
	if purgeN.Load() != 1 {
		t.Fatalf("清除回调计数 = %d", purgeN.Load())
	}
}

// TestObserversNilAndPanic 空回调与 panic 回调不得影响主路径。
func TestObserversNilAndPanic(t *testing.T) {
	m := NewManager()
	m.SetObservers(Observers{
		OnHit: func(string) { panic("回调炸了") },
	})
	m.Reload(nil, Settings{Enabled: true, MaxBytes: 1 << 20, MaxObjectBytes: 1 << 16, DefaultTTL: time.Minute})
	m.Put("s|h|/x", &Entry{Status: 200, Header: http.Header{}, Body: []byte("x")}, time.Minute)
	if _, ok := m.Get("s|h|/x", time.Now().Add(time.Second)); !ok {
		t.Fatal("panic 回调不应影响命中")
	}
	m2 := NewManager()
	m2.Reload(nil, Settings{Enabled: true, MaxBytes: 1 << 20, MaxObjectBytes: 1 << 16, DefaultTTL: time.Minute})
	m2.Put("s|h|/y", &Entry{Status: 200, Header: http.Header{}, Body: []byte("y")}, time.Minute)
	if _, ok := m2.Get("s|h|/y", time.Now().Add(time.Second)); !ok {
		t.Fatal("未注入回调应完全无感")
	}
}
