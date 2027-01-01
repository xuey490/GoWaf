package model

// NodeEvent 边缘节点上报的事件（Master 侧汇聚存储）。
//
// 与主表 events 分离：节点事件只做只读汇聚与排查，不参与本机统计/告警/自动封禁，
// 避免多节点事件混入主事件流造成口径污染；按 node_id + ts 建索引支持节点详情分页。
type NodeEvent struct {
	ID         uint   `gorm:"primaryKey;autoIncrement" json:"id"`                                 // 主键，自增
	NodeID     uint   `gorm:"column:node_id;not null;index" json:"nodeId"`                        // 所属节点 ID
	NodeName   string `gorm:"column:node_name;size:64;not null;default:''" json:"nodeName"`       // 节点名（冗余，便于展示）
	TS         int64  `gorm:"column:ts;not null;default:0" json:"ts"`                             // 事件时间（Unix 毫秒）
	ClientIP   string `gorm:"column:client_ip;size:64;not null;default:''" json:"clientIp"`       // 客户端 IP
	Site       string `gorm:"column:site;size:64;not null;default:''" json:"site"`                // 站点名
	Country    string `gorm:"column:country;size:64;not null;default:''" json:"country"`          // 国家代码
	Method     string `gorm:"column:method;size:8;not null;default:''" json:"method"`             // HTTP 方法
	Host       string `gorm:"column:host;size:128;not null;default:''" json:"host"`               // Host
	Path       string `gorm:"column:path;size:1024;not null;default:''" json:"path"`              // 路径
	Query      string `gorm:"column:query;size:2048;not null;default:''" json:"query"`            // 查询串
	Status     int    `gorm:"column:status;not null;default:0" json:"status"`                     // 状态码
	Action     string `gorm:"column:action;size:16;not null;default:''" json:"action"`            // 处置动作
	Score      int    `gorm:"column:score;not null;default:0" json:"score"`                       // 风险分
	Categories string `gorm:"column:categories;size:255;not null;default:'[]'" json:"categories"` // 攻击类别 JSON 数组
	RuleIDs    string `gorm:"column:rule_ids;size:512;not null;default:'[]'" json:"ruleIds"`      // 规则 ID JSON 数组
	UA         string `gorm:"column:ua;size:512;not null;default:''" json:"ua"`                   // User-Agent
	ReqID      string `gorm:"column:req_id;size:64;not null;default:''" json:"reqId"`             // 请求 ID
	CreatedAt  int64  `gorm:"column:created_at;not null;default:0" json:"createdAt"`              // 入库时间（Unix 毫秒）
}

// TableName 指定 NodeEvent 模型对应的数据库表名。
func (NodeEvent) TableName() string { return "node_events" }
