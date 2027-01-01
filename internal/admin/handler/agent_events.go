// 节点事件汇聚：Agent 批量上报事件 → Master 存入 node_events；
// 节点详情接口按节点分页查询，并回写节点累计计数/最近事件时间。
package handler

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"gowaf/internal/admin/response"
	"gowaf/internal/store"
	"gowaf/internal/store/model"
)

// agentEventIn Agent 上报的单条事件。
type agentEventIn struct {
	TS         int64    `json:"ts"`
	ClientIP   string   `json:"clientIp"`
	Site       string   `json:"site"`
	Country    string   `json:"country"`
	Method     string   `json:"method"`
	Host       string   `json:"host"`
	Path       string   `json:"path"`
	Query      string   `json:"query"`
	Status     int      `json:"status"`
	Action     string   `json:"action"`
	Score      int      `json:"score"`
	Categories []string `json:"categories"`
	RuleIDs    []string `json:"ruleIds"`
	UA         string   `json:"ua"`
	ReqID      string   `json:"reqId"`
}

// agentEventsReq Agent 事件批量上报请求体（单批上限 1000 条）。
type agentEventsReq struct {
	Node   string         `json:"node"`
	Events []agentEventIn `json:"events"`
}

// AgentEvents 接收节点 Agent 上报的事件批次并落 node_events 表。
// 路由：POST /api/agent/events（Agent 令牌）。
// 语义：节点不存在时返回 404（Agent 先心跳注册）；单批超过 1000 条拒绝。
func (s *Server) AgentEvents(c *gin.Context) {
	if !s.checkAgentToken(c) {
		return
	}
	var in agentEventsReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "参数格式错误")
		return
	}
	name := strings.TrimSpace(in.Node)
	if name == "" {
		response.BadRequest(c, "node 不能为空")
		return
	}
	if len(in.Events) == 0 {
		response.OK(c, gin.H{"accepted": 0})
		return
	}
	if len(in.Events) > 1000 {
		response.BadRequest(c, "单批事件上限 1000 条")
		return
	}
	var node model.Node
	if err := s.Store.Gorm().Where("name = ?", name).First(&node).Error; err != nil {
		response.NotFound(c, "节点不存在，请先发送心跳注册")
		return
	}
	now := store.NowMS()
	rows := make([]model.NodeEvent, 0, len(in.Events))
	var maxTS int64
	for _, e := range in.Events {
		ts := e.TS
		if ts <= 0 {
			ts = now
		}
		if ts > maxTS {
			maxTS = ts
		}
		cats, _ := json.Marshal(nonNil(e.Categories))
		rids, _ := json.Marshal(nonNil(e.RuleIDs))
		rows = append(rows, model.NodeEvent{
			NodeID: node.ID, NodeName: node.Name, TS: ts,
			ClientIP: e.ClientIP, Site: e.Site, Country: e.Country,
			Method: e.Method, Host: e.Host, Path: e.Path, Query: e.Query,
			Status: e.Status, Action: e.Action, Score: e.Score,
			Categories: string(cats), RuleIDs: string(rids),
			UA: e.UA, ReqID: e.ReqID, CreatedAt: now,
		})
	}
	err := s.Store.Gorm().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&rows).Error; err != nil {
			return err
		}
		return tx.Model(&model.Node{}).Where("id = ?", node.ID).Updates(map[string]any{
			"event_count":   gorm.Expr("event_count + ?", len(rows)),
			"last_event_at": gorm.Expr("MAX(last_event_at, ?)", maxTS),
			"updated_at":    now,
		}).Error
	})
	if err != nil {
		s.failDB(c, err)
		return
	}
	response.OK(c, gin.H{"accepted": len(rows), "nodeId": node.ID})
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// NodeEvents 分页查询某节点汇聚的事件（按时间倒序）。
// 路由：GET /api/nodes/:id/events?limit=100&offset=0（仅需登录）。
func (s *Server) NodeEvents(c *gin.Context) {
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	var node model.Node
	if err := s.Store.Gorm().First(&node, id).Error; err != nil {
		response.NotFound(c, "节点不存在")
		return
	}
	limit := 100
	offset := 0
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	if v := c.Query("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	q := s.Store.Gorm().Model(&model.NodeEvent{}).Where("node_id = ?", node.ID)
	if act := strings.TrimSpace(c.Query("action")); act != "" {
		q = q.Where("action = ?", act)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		s.failDB(c, err)
		return
	}
	var rows []model.NodeEvent
	if err := q.Order("ts DESC, id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		s.failDB(c, err)
		return
	}
	response.OK(c, gin.H{"list": rows, "total": total, "limit": limit, "offset": offset})
}
