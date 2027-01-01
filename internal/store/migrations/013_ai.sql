-- AI 助手：服务商/模型/会话/评估/建议/工具审计/用量。全部表由 GORM 模型
-- internal/store/model/ai.go 对应；删除服务商级联删除其模型。

CREATE TABLE ai_providers (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  name          TEXT    NOT NULL,
  vendor        TEXT    NOT NULL,
  protocol      TEXT    NOT NULL,
  base_url      TEXT    NOT NULL,
  models_url    TEXT    NOT NULL DEFAULT '',
  api_key_enc   TEXT    NOT NULL DEFAULT '',
  key_id        TEXT    NOT NULL DEFAULT 'v1',
  proxy         TEXT    NOT NULL DEFAULT '',
  allow_private INTEGER NOT NULL DEFAULT 0,
  extra_headers TEXT    NOT NULL DEFAULT '{}',
  enabled       INTEGER NOT NULL DEFAULT 1,
  last_test_at  INTEGER NOT NULL DEFAULT 0,
  last_test_ok  INTEGER NOT NULL DEFAULT -1,
  last_error    TEXT    NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

CREATE TABLE ai_models (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  provider_id    INTEGER NOT NULL REFERENCES ai_providers(id) ON DELETE CASCADE,
  model_id       TEXT    NOT NULL,
  display_name   TEXT    NOT NULL DEFAULT '',
  source         TEXT    NOT NULL DEFAULT 'catalog',
  enabled        INTEGER NOT NULL DEFAULT 1,
  is_default     INTEGER NOT NULL DEFAULT 0,
  context_window INTEGER NOT NULL DEFAULT 0,
  supports_tools INTEGER NOT NULL DEFAULT 1,
  last_test_at   INTEGER NOT NULL DEFAULT 0,
  last_error     TEXT    NOT NULL DEFAULT '',
  created_at     INTEGER NOT NULL,
  updated_at     INTEGER NOT NULL,
  UNIQUE(provider_id, model_id)
);

CREATE TABLE ai_conversations (
  id            TEXT    PRIMARY KEY,
  title         TEXT    NOT NULL DEFAULT '',
  model         TEXT    NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  message_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE ai_messages (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  conversation_id TEXT    NOT NULL,
  role            TEXT    NOT NULL,
  content         TEXT    NOT NULL DEFAULT '',
  tool_calls      TEXT    NOT NULL DEFAULT '[]',
  tokens_in       INTEGER NOT NULL DEFAULT 0,
  tokens_out      INTEGER NOT NULL DEFAULT 0,
  latency_ms      INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL
);
CREATE INDEX idx_ai_msg_conv ON ai_messages(conversation_id, id);

CREATE TABLE ai_assessments (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  event_id       INTEGER NOT NULL DEFAULT 0,
  ip             TEXT    NOT NULL DEFAULT '',
  site           TEXT    NOT NULL DEFAULT '',
  verdict        TEXT    NOT NULL,
  confidence     REAL    NOT NULL,
  attack_type    TEXT    NOT NULL DEFAULT '',
  summary        TEXT    NOT NULL DEFAULT '',
  evidence       TEXT    NOT NULL DEFAULT '[]',
  recommended    TEXT    NOT NULL DEFAULT 'none',
  ban_ttl_s      INTEGER NOT NULL DEFAULT 0,
  proposed_rule  TEXT    NOT NULL DEFAULT '',
  fp_risk        TEXT    NOT NULL DEFAULT 'low',
  rule_gap       INTEGER NOT NULL DEFAULT 0,
  source         TEXT    NOT NULL DEFAULT 'manual',
  model          TEXT    NOT NULL DEFAULT '',
  tokens_in      INTEGER NOT NULL DEFAULT 0,
  tokens_out     INTEGER NOT NULL DEFAULT 0,
  latency_ms     INTEGER NOT NULL DEFAULT 0,
  status         TEXT    NOT NULL DEFAULT 'pending',
  action_detail  TEXT    NOT NULL DEFAULT '{}',
  created_at     INTEGER NOT NULL
);
CREATE INDEX idx_ai_assess_event ON ai_assessments(event_id);
CREATE INDEX idx_ai_assess_ip    ON ai_assessments(ip, created_at);

CREATE TABLE ai_rule_proposals (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  type          TEXT    NOT NULL,
  rule_id       TEXT    NOT NULL DEFAULT '',
  before        TEXT    NOT NULL DEFAULT '{}',
  after         TEXT    NOT NULL,
  rationale     TEXT    NOT NULL DEFAULT '',
  test_evidence TEXT    NOT NULL DEFAULT '{}',
  assessment_id INTEGER NOT NULL DEFAULT 0,
  status        TEXT    NOT NULL DEFAULT 'pending',
  created_by    TEXT    NOT NULL DEFAULT '',
  reviewed_by   TEXT    NOT NULL DEFAULT '',
  applied_at    INTEGER NOT NULL DEFAULT 0,
  observe_until INTEGER NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX idx_ai_prop_status ON ai_rule_proposals(status, id);

CREATE TABLE ai_tool_calls (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  conversation_id TEXT    NOT NULL DEFAULT '',
  assessment_id   INTEGER NOT NULL DEFAULT 0,
  tool            TEXT    NOT NULL,
  risk            TEXT    NOT NULL,
  decision        TEXT    NOT NULL,
  args            TEXT    NOT NULL DEFAULT '',
  result_digest   TEXT    NOT NULL DEFAULT '',
  ok              INTEGER NOT NULL DEFAULT 1,
  duration_ms     INTEGER NOT NULL DEFAULT 0,
  operator        TEXT    NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL
);
CREATE INDEX idx_ai_tool_created ON ai_tool_calls(created_at);

CREATE TABLE ai_usage_daily (
  day         TEXT    NOT NULL,
  provider_id INTEGER NOT NULL,
  model       TEXT    NOT NULL,
  calls       INTEGER NOT NULL DEFAULT 0,
  tokens_in   INTEGER NOT NULL DEFAULT 0,
  tokens_out  INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, provider_id, model)
);