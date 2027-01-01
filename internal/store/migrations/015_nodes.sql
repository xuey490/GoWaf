-- 节点管理补全：节点配置版本/事件计数列 + 节点事件汇聚表（Master 侧接收 Agent 上报）。
ALTER TABLE nodes ADD COLUMN config_version TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN event_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE nodes ADD COLUMN last_event_at INTEGER NOT NULL DEFAULT 0;

CREATE TABLE node_events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  node_id    INTEGER NOT NULL,
  node_name  TEXT    NOT NULL DEFAULT '',
  ts         INTEGER NOT NULL DEFAULT 0,
  client_ip  TEXT    NOT NULL DEFAULT '',
  site       TEXT    NOT NULL DEFAULT '',
  country    TEXT    NOT NULL DEFAULT '',
  method     TEXT    NOT NULL DEFAULT '',
  host       TEXT    NOT NULL DEFAULT '',
  path       TEXT    NOT NULL DEFAULT '',
  query      TEXT    NOT NULL DEFAULT '',
  status     INTEGER NOT NULL DEFAULT 0,
  action     TEXT    NOT NULL DEFAULT '',
  score      INTEGER NOT NULL DEFAULT 0,
  categories TEXT    NOT NULL DEFAULT '[]',
  rule_ids   TEXT    NOT NULL DEFAULT '[]',
  ua         TEXT    NOT NULL DEFAULT '',
  req_id     TEXT    NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX idx_node_events_node_ts ON node_events(node_id, ts);
