package nodeagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// TestAgentSyncFlow 验证完整联动：心跳 → 配置应用（设置/规则/站点）→ 事件上报 → 版本去重。
func TestAgentSyncFlow(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "edge.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	for i := 0; i < 2; i++ {
		if err := st.Gorm().Create(&model.Event{
			TS: now + int64(i), Site: "demo", ClientIP: "203.0.113.9",
			Method: "GET", Host: "demo.local", Path: "/a", Action: "block",
			Score: 70, Categories: `["sqli"]`, RuleIDs: `["sqli-union"]`,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	st.Close()

	var mu sync.Mutex
	heartbeats := []map[string]any{}
	eventBatches := []int{}
	configHits := 0
	version := "v1"

	master := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Agent-Token") != "tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/agent/heartbeat":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			heartbeats = append(heartbeats, m)
			_, _ = w.Write([]byte(`{"status":"online"}`))
		case "/api/agent/config":
			configHits++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "test", "configVersion": version,
				"sites": []map[string]any{{
					"id": 1, "name": "demo", "hosts": []string{"demo.local"},
					"upstream": "http://127.0.0.1:8080", "enabled": 1,
					"detectBody": 1, "maxBodyBytes": 262144, "whitelistPaths": []string{},
				}},
				"settings": map[string]string{"engine.mode": "protect"},
				"rules": []map[string]any{{
					"id": "r-test", "name": "测试规则", "category": "sqli", "score": 40,
					"targets": []string{"query"}, "keywords": []string{"union"}, "pattern": "union select",
					"action": "block", "enabled": 1,
				}},
			})
		case "/api/agent/events":
			var in struct {
				Node   string           `json:"node"`
				Events []map[string]any `json:"events"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Node != "edge-1" {
				http.Error(w, "bad node", http.StatusBadRequest)
				return
			}
			eventBatches = append(eventBatches, len(in.Events))
			_, _ = w.Write([]byte(`{"accepted":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer master.Close()

	var localMu sync.Mutex
	settingsCalls := 0
	ruleImports := 0
	siteCreates := 0
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer lt" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		localMu.Lock()
		defer localMu.Unlock()
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/api/settings":
			settingsCalls++
			var m map[string]string
			_ = json.NewDecoder(r.Body).Decode(&m)
			if m["engine.mode"] != "protect" {
				http.Error(w, "bad settings", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/rules/import":
			ruleImports++
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/sites":
			_, _ = w.Write([]byte(`{"records":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/sites":
			siteCreates++
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer local.Close()

	ag, err := New(Options{
		MasterURL: master.URL, Token: "tok", Name: "edge-1", Version: "test",
		DBPath: dbPath, StatePath: filepath.Join(dir, "state.json"),
		ConfigOut: filepath.Join(dir, "snapshot.json"),
		LocalURL:  local.URL, LocalToken: "lt",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ag.Close() })
	ctx := context.Background()
	if err := ag.Tick(ctx); err != nil {
		t.Fatalf("第一轮失败: %v", err)
	}
	// 配置已应用一次、事件已上报 2 条、快照落盘
	if settingsCalls != 1 || ruleImports != 1 || siteCreates != 1 {
		t.Fatalf("本地应用次数不符: settings=%d rules=%d sites=%d", settingsCalls, ruleImports, siteCreates)
	}
	if len(eventBatches) != 1 || eventBatches[0] != 2 {
		t.Fatalf("事件上报不符: %v", eventBatches)
	}
	if _, err := os.Stat(filepath.Join(dir, "snapshot.json")); err != nil {
		t.Fatalf("快照未落盘: %v", err)
	}
	if ag.State().ConfigVersion != "v1" || ag.State().LastEventID == 0 {
		t.Fatalf("状态不符: %+v", ag.State())
	}
	// 第二轮：版本未变不重复应用；事件不重复上报
	if err := ag.Tick(ctx); err != nil {
		t.Fatalf("第二轮失败: %v", err)
	}
	if settingsCalls != 1 || len(eventBatches) != 1 {
		t.Fatalf("第二轮重复应用/上报: settings=%d batches=%v", settingsCalls, eventBatches)
	}
	// 心跳里带上了已应用版本号
	mu.Lock()
	lastHB := heartbeats[len(heartbeats)-1]
	mu.Unlock()
	if lastHB["configVersion"] != "v1" {
		t.Fatalf("心跳未带配置版本: %v", lastHB)
	}
	// 主节点版本升级 → 第三轮重新应用
	mu.Lock()
	version = "v2"
	mu.Unlock()
	if err := ag.Tick(ctx); err != nil {
		t.Fatalf("第三轮失败: %v", err)
	}
	if settingsCalls != 2 {
		t.Fatalf("版本变化未重新应用: settings=%d", settingsCalls)
	}
}
