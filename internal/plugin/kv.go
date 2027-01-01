package plugin

import (
	"strconv"
	"sync"
	"time"
)

// kvStore 插件进程内 KV（用于跨事件的窗口计数/去重）：按插件命名空间隔离，
// 带 TTL 自动过期与容量上限，重启即清空（不落库，避免脚本状态污染主库）。
type kvStore struct {
	mu sync.Mutex
	m  map[uint]map[string]kvEntry
}

type kvEntry struct {
	val string
	exp int64 // Unix 毫秒；0 表示永不过期
}

const (
	kvMaxKeysPerPlugin = 4096
	kvMaxTTLSec        = 86400
	kvDefaultTTLSec    = 3600
)

func newKV() *kvStore { return &kvStore{m: map[uint]map[string]kvEntry{}} }

func (k *kvStore) ns(id uint) map[string]kvEntry {
	ns := k.m[id]
	if ns == nil {
		ns = map[string]kvEntry{}
		k.m[id] = ns
	}
	return ns
}

func (k *kvStore) prune(ns map[string]kvEntry, now int64) {
	for key, e := range ns {
		if e.exp > 0 && e.exp <= now {
			delete(ns, key)
		}
	}
}

func (k *kvStore) get(id uint, key string) (string, bool) {
	if k == nil || key == "" {
		return "", false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	ns := k.ns(id)
	e, ok := ns[key]
	if !ok {
		return "", false
	}
	if e.exp > 0 && e.exp <= time.Now().UnixMilli() {
		delete(ns, key)
		return "", false
	}
	return e.val, true
}

func (k *kvStore) set(id uint, key, val string, ttlSec int64) {
	if k == nil || key == "" {
		return
	}
	if len(key) > 256 {
		key = key[:256]
	}
	if len(val) > 2048 {
		val = val[:2048]
	}
	if ttlSec <= 0 {
		ttlSec = kvDefaultTTLSec
	}
	if ttlSec > kvMaxTTLSec {
		ttlSec = kvMaxTTLSec
	}
	now := time.Now().UnixMilli()
	k.mu.Lock()
	defer k.mu.Unlock()
	ns := k.ns(id)
	if _, exists := ns[key]; !exists && len(ns) >= kvMaxKeysPerPlugin {
		k.prune(ns, now)
		if len(ns) >= kvMaxKeysPerPlugin {
			return
		}
	}
	ns[key] = kvEntry{val: val, exp: now + ttlSec*1000}
}

func (k *kvStore) del(id uint, key string) {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.ns(id), key)
}

func (k *kvStore) incr(id uint, key string, ttlSec int64) int64 {
	if k == nil || key == "" {
		return 0
	}
	if ttlSec <= 0 {
		ttlSec = kvDefaultTTLSec
	}
	if ttlSec > kvMaxTTLSec {
		ttlSec = kvMaxTTLSec
	}
	now := time.Now().UnixMilli()
	k.mu.Lock()
	defer k.mu.Unlock()
	ns := k.ns(id)
	if _, exists := ns[key]; !exists && len(ns) >= kvMaxKeysPerPlugin {
		k.prune(ns, now)
		if len(ns) >= kvMaxKeysPerPlugin {
			return 0
		}
	}
	e, ok := ns[key]
	if !ok || (e.exp > 0 && e.exp <= now) {
		ns[key] = kvEntry{val: "1", exp: now + ttlSec*1000}
		return 1
	}
	n, _ := strconv.ParseInt(e.val, 10, 64)
	n++
	e.val = strconv.FormatInt(n, 10)
	ns[key] = e
	return n
}
