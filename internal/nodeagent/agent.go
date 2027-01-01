// Package nodeagent 实现边缘节点 Agent：心跳注册 → 拉取主节点配置快照并应用 →
// 读取本地事件库并批量上报主节点。Agent 是可选旁路组件，不改变节点自身 WAF 行为。
//
// 主节点接口契约（见 internal/admin/handler/extensions.go 与 agent_events.go）：
//   - POST /api/agent/heartbeat  {name,address,line,region,version,configVersion}
//   - GET  /api/agent/config     → {configVersion,sites,settings,rules,...}
//   - POST /api/agent/events     {node, events:[...]}
//
// 认证头：X-Agent-Token（控制台「节点管理」生成）。
//
// 本地应用（可选，-local-url + -local-token）通过本机 GoWAF 管理 API 落地：
// 设置 PUT /api/settings、规则 POST /api/rules/import、站点按名称 upsert。
package nodeagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gowaf/internal/store/model"
)

// Options Agent 运行参数。
type Options struct {
	MasterURL  string        // 主节点控制面地址，如 http://10.0.0.1:8899
	Token      string        // 节点 Agent 令牌（node.agent_token）
	Name       string        // 节点名称（与主节点节点表唯一键一致）
	Address    string        // 上报的数据面地址（可选）
	Line       string        // 线路（可选）
	Region     string        // 地域（可选）
	Version    string        // 节点程序版本（可选）
	Interval   time.Duration // 轮询间隔（默认 10s）
	DBPath     string        // 本地事件库路径（如 /www/server/gowaf/data/gowaf.db）
	StatePath  string        // 状态文件（记录 lastEventId/configVersion，空=仅内存）
	ConfigOut  string        // 配置快照落盘路径（空=不落盘）
	LocalURL   string        // 本机控制台地址（空=只拉取不应用）
	LocalToken string        // 本机 API Token（需 settings/rule/site 写权限）
	Once       bool          // 只执行一轮（调试/测试用）
}

// Snapshot 主节点下发的配置快照。
type Snapshot struct {
	Version       string            `json:"version"`
	ConfigVersion string            `json:"configVersion"`
	Sites         []SiteSnap        `json:"sites"`
	Settings      map[string]string `json:"settings"`
	Rules         []RuleSnap        `json:"rules"`
	Policies      int               `json:"policies"`
}

// SiteSnap 站点快照（与主节点 siteDTO 对齐）。
type SiteSnap struct {
	ID           uint            `json:"id"`
	Name         string          `json:"name"`
	Hosts        []string        `json:"hosts"`
	Upstream     string          `json:"upstream"`
	Enabled      int             `json:"enabled"`
	DetectBody   int             `json:"detectBody"`
	MaxBodyBytes int             `json:"maxBodyBytes"`
	Whitelist    []string        `json:"whitelistPaths"`
	ProtectCfg   json.RawMessage `json:"protectCfg"`
	BlockPage    json.RawMessage `json:"blockPage"`
	BehindCDN    string          `json:"behindCdn"`
}

// RuleSnap 规则快照。
type RuleSnap struct {
	ID       string   `json:"id" yaml:"id"`
	Name     string   `json:"name" yaml:"name"`
	Category string   `json:"category" yaml:"category"`
	Score    int      `json:"score" yaml:"score"`
	Targets  []string `json:"targets" yaml:"targets,omitempty"`
	Keywords []string `json:"keywords" yaml:"keywords,omitempty"`
	Pattern  string   `json:"pattern" yaml:"pattern,omitempty"`
	Action   string   `json:"action" yaml:"action,omitempty"`
	Priority int      `json:"priority" yaml:"priority,omitempty"`
	Remark   string   `json:"remark" yaml:"remark,omitempty"`
	Group    string   `json:"group" yaml:"group,omitempty"`
	Mode     string   `json:"mode" yaml:"mode,omitempty"`
	Source   string   `json:"source" yaml:"source,omitempty"`
	Vendor   string   `json:"vendor" yaml:"vendor,omitempty"`
	Version  string   `json:"version" yaml:"version,omitempty"`
	Enabled  int      `json:"enabled" yaml:"enabled,omitempty"`
}

// agentState 持久化状态。
type agentState struct {
	LastEventID   int64  `json:"lastEventId"`
	ConfigVersion string `json:"configVersion"`
}

// Agent 节点代理实例。
type Agent struct {
	opt    Options
	client *http.Client
	state  agentState
	db     *gorm.DB
}

// New 创建 Agent（校验必填参数）。
func New(opt Options) (*Agent, error) {
	if strings.TrimSpace(opt.MasterURL) == "" {
		return nil, fmt.Errorf("master 地址不能为空")
	}
	if strings.TrimSpace(opt.Token) == "" {
		return nil, fmt.Errorf("token 不能为空")
	}
	if strings.TrimSpace(opt.Name) == "" {
		return nil, fmt.Errorf("name 不能为空")
	}
	if opt.Interval <= 0 {
		opt.Interval = 10 * time.Second
	}
	opt.MasterURL = strings.TrimRight(opt.MasterURL, "/")
	opt.LocalURL = strings.TrimRight(opt.LocalURL, "/")
	a := &Agent{opt: opt, client: &http.Client{Timeout: 15 * time.Second}}
	a.loadState()
	return a, nil
}

// Run 循环执行（Once=true 时只执行一轮）。ctx 取消后退出。
func (a *Agent) Run(ctx context.Context) error {
	defer a.closeDB()
	if a.opt.Once {
		return a.Tick(ctx)
	}
	t := time.NewTicker(a.opt.Interval)
	defer t.Stop()
	log.Printf("[agent] 启动：name=%s master=%s interval=%s", a.opt.Name, a.opt.MasterURL, a.opt.Interval)
	for {
		select {
		case <-ctx.Done():
			log.Printf("[agent] 退出")
			return nil
		case <-t.C:
			if err := a.Tick(ctx); err != nil {
				log.Printf("[agent] 本轮执行出错: %v", err)
			}
		}
	}
}

// Tick 执行一轮：心跳 → 拉取并应用配置（版本变化时）→ 上报事件。
func (a *Agent) Tick(ctx context.Context) error {
	var errs []string
	if err := a.heartbeat(ctx); err != nil {
		errs = append(errs, "心跳: "+err.Error())
	}
	if err := a.pullConfig(ctx); err != nil {
		errs = append(errs, "配置: "+err.Error())
	}
	if err := a.shipEvents(ctx); err != nil {
		errs = append(errs, "事件上报: "+err.Error())
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// State 返回当前状态副本（测试/调试用）。
func (a *Agent) State() agentState { return a.state }

func (a *Agent) heartbeat(ctx context.Context) error {
	body := map[string]any{
		"name": a.opt.Name, "address": a.opt.Address, "line": a.opt.Line,
		"region": a.opt.Region, "version": a.opt.Version,
		"configVersion": a.state.ConfigVersion,
	}
	_, err := a.doJSON(ctx, http.MethodPost, a.opt.MasterURL+"/api/agent/heartbeat", "X-Agent-Token", a.opt.Token, body)
	return err
}

func (a *Agent) pullConfig(ctx context.Context) error {
	raw, err := a.doJSON(ctx, http.MethodGet, a.opt.MasterURL+"/api/agent/config", "X-Agent-Token", a.opt.Token, nil)
	if err != nil {
		return err
	}
	var snap Snapshot
	if err := json.Unmarshal(unwrapData(raw), &snap); err != nil {
		return fmt.Errorf("解析配置快照失败: %w", err)
	}
	if snap.ConfigVersion == "" {
		return fmt.Errorf("主节点返回空 configVersion")
	}
	if snap.ConfigVersion == a.state.ConfigVersion {
		return nil // 版本未变，跳过应用
	}
	if a.opt.ConfigOut != "" {
		if err := writeFileAtomic(a.opt.ConfigOut, raw); err != nil {
			return fmt.Errorf("写配置快照失败: %w", err)
		}
	}
	if a.opt.LocalURL != "" && a.opt.LocalToken != "" {
		if err := a.applyLocal(ctx, &snap); err != nil {
			return fmt.Errorf("本地应用失败: %w", err)
		}
	}
	a.state.ConfigVersion = snap.ConfigVersion
	a.saveState()
	log.Printf("[agent] 配置已更新: version=%s sites=%d rules=%d settings=%d",
		snap.ConfigVersion, len(snap.Sites), len(snap.Rules), len(snap.Settings))
	return nil
}

// applyLocal 把快照应用到本机 GoWAF：设置全量 PUT、规则 YAML 导入、站点按名称 upsert。
func (a *Agent) applyLocal(ctx context.Context, snap *Snapshot) error {
	if len(snap.Settings) > 0 {
		if _, err := a.doJSON(ctx, http.MethodPut, a.opt.LocalURL+"/api/settings", "Authorization", "Bearer "+a.opt.LocalToken, snap.Settings); err != nil {
			return fmt.Errorf("应用设置: %w", err)
		}
	}
	if len(snap.Rules) > 0 {
		text, err := yaml.Marshal(snap.Rules)
		if err != nil {
			return fmt.Errorf("序列化规则: %w", err)
		}
		payload := map[string]any{"text": string(text), "mode": "merge"}
		if _, err := a.doJSON(ctx, http.MethodPost, a.opt.LocalURL+"/api/rules/import", "Authorization", "Bearer "+a.opt.LocalToken, payload); err != nil {
			return fmt.Errorf("导入规则: %w", err)
		}
	}
	// 站点 upsert：先取本机现有站点（name → id），缺失则创建、存在则更新。
	raw, err := a.doJSON(ctx, http.MethodGet, a.opt.LocalURL+"/api/sites", "Authorization", "Bearer "+a.opt.LocalToken, nil)
	if err != nil {
		return fmt.Errorf("读取本地站点: %w", err)
	}
	var local struct {
		Records []struct {
			ID   uint   `json:"id"`
			Name string `json:"name"`
		} `json:"records"`
	}
	if err := json.Unmarshal(unwrapData(raw), &local); err != nil {
		return fmt.Errorf("解析本地站点: %w", err)
	}
	ids := map[string]uint{}
	for _, r := range local.Records {
		ids[r.Name] = r.ID
	}
	for _, s := range snap.Sites {
		body := sitePayload(s)
		if id, ok := ids[s.Name]; ok {
			if _, err := a.doJSON(ctx, http.MethodPut, fmt.Sprintf("%s/api/sites/%d", a.opt.LocalURL, id), "Authorization", "Bearer "+a.opt.LocalToken, body); err != nil {
				return fmt.Errorf("更新站点 %s: %w", s.Name, err)
			}
		} else {
			if _, err := a.doJSON(ctx, http.MethodPost, a.opt.LocalURL+"/api/sites", "Authorization", "Bearer "+a.opt.LocalToken, body); err != nil {
				return fmt.Errorf("创建站点 %s: %w", s.Name, err)
			}
		}
	}
	return nil
}

// sitePayload 把快照站点转为站点管理 API 的入参结构。
func sitePayload(s SiteSnap) map[string]any {
	body := map[string]any{
		"name": s.Name, "hosts": s.Hosts, "upstream": s.Upstream,
		"enabled": s.Enabled, "detectBody": s.DetectBody, "maxBodyBytes": s.MaxBodyBytes,
		"whitelistPaths": s.Whitelist, "behindCdn": s.BehindCDN,
	}
	if len(s.ProtectCfg) > 0 && string(s.ProtectCfg) != "null" {
		body["protectCfg"] = json.RawMessage(s.ProtectCfg)
	}
	if len(s.BlockPage) > 0 && string(s.BlockPage) != "null" {
		body["blockPage"] = json.RawMessage(s.BlockPage)
	}
	return body
}

// shipEvents 把本地事件库中 id > lastEventID 的事件分批上报主节点。
func (a *Agent) shipEvents(ctx context.Context) error {
	if a.opt.DBPath == "" {
		return nil
	}
	db, err := a.openDB()
	if err != nil {
		return err
	}
	const batch = 500
	for round := 0; round < 20; round++ {
		var rows []model.Event
		if err := db.Where("id > ?", a.state.LastEventID).Order("id ASC").Limit(batch).Find(&rows).Error; err != nil {
			return fmt.Errorf("读取本地事件: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		events := make([]map[string]any, 0, len(rows))
		for _, e := range rows {
			events = append(events, map[string]any{
				"ts": e.TS, "clientIp": e.ClientIP, "site": e.Site, "country": e.Country,
				"method": e.Method, "host": e.Host, "path": e.Path, "query": e.Query,
				"status": e.Status, "action": e.Action, "score": e.Score,
				"categories": parseJSONList(e.Categories), "ruleIds": parseJSONList(e.RuleIDs),
				"ua": e.UA, "reqId": e.ReqID,
			})
		}
		payload := map[string]any{"node": a.opt.Name, "events": events}
		if _, err := a.doJSON(ctx, http.MethodPost, a.opt.MasterURL+"/api/agent/events", "X-Agent-Token", a.opt.Token, payload); err != nil {
			return fmt.Errorf("上报事件: %w", err)
		}
		a.state.LastEventID = int64(rows[len(rows)-1].ID)
		a.saveState()
		if len(rows) < batch {
			return nil
		}
	}
	return nil
}

func (a *Agent) openDB() (*gorm.DB, error) {
	if a.db != nil {
		return a.db, nil
	}
	if _, err := os.Stat(a.opt.DBPath); err != nil {
		return nil, fmt.Errorf("本地事件库不存在: %s", a.opt.DBPath)
	}
	db, err := gorm.Open(sqlite.Open(a.opt.DBPath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, fmt.Errorf("打开本地事件库失败: %w", err)
	}
	a.db = db
	return db, nil
}

// Close 释放本地事件库连接（测试/嵌入场景在 Tick 循环结束后调用）。
func (a *Agent) Close() { a.closeDB() }

func (a *Agent) closeDB() {
	if a.db != nil {
		if sqlDB, err := a.db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		a.db = nil
	}
}

func (a *Agent) doJSON(ctx context.Context, method, url, authHeader, authValue string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authHeader != "" {
		req.Header.Set(authHeader, authValue)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s → HTTP %d: %s", method, url, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

func (a *Agent) loadState() {
	if a.opt.StatePath == "" {
		return
	}
	b, err := os.ReadFile(a.opt.StatePath)
	if err != nil {
		return
	}
	_ = json.Unmarshal(b, &a.state)
}

func (a *Agent) saveState() {
	if a.opt.StatePath == "" {
		return
	}
	b, _ := json.Marshal(a.state)
	if err := writeFileAtomic(a.opt.StatePath, b); err != nil {
		log.Printf("[agent] 写状态文件失败: %v", err)
	}
}

func writeFileAtomic(path string, data []byte) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// unwrapData 兼容控制面统一响应封装 {code,msg,data}：有 data 字段则取 data，
// 否则按裸对象解析（测试桩/旧接口兼容）。
func unwrapData(raw []byte) []byte {
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &env) == nil && len(env.Data) > 0 && string(env.Data) != "null" {
		return env.Data
	}
	return raw
}

func parseJSONList(raw string) []string {
	var out []string
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	if out == nil {
		out = []string{}
	}
	return out
}
