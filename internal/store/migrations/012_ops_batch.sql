-- 运维批次（v1.7.0）：
-- 1. JA4 指纹运营规则表：对单个 TLS 客户端指纹做 block/allow/observe 三态处置
-- 2. 远程规则包订阅表：定时拉取外部规则源，SHA-256 校验后导入
-- 3. site_upstreams 健康探测与 HTTP/2 列：probe_path / probe_codes / http2

CREATE TABLE IF NOT EXISTS ja4_rules (
  fingerprint TEXT PRIMARY KEY,
  category    TEXT NOT NULL DEFAULT '',
  action      TEXT NOT NULL DEFAULT 'block',
  remark      TEXT NOT NULL DEFAULT '',
  source      TEXT NOT NULL DEFAULT 'manual',
  enabled     INTEGER NOT NULL DEFAULT 1,
  created_at  INTEGER NOT NULL DEFAULT 0,
  updated_at  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS rulepacks (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT NOT NULL,
  source_url   TEXT NOT NULL DEFAULT '',
  sha256       TEXT NOT NULL DEFAULT '',
  format       TEXT NOT NULL DEFAULT 'seclang',
  enabled      INTEGER NOT NULL DEFAULT 1,
  last_sync_at INTEGER NOT NULL DEFAULT 0,
  last_error   TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL DEFAULT 0,
  updated_at   INTEGER NOT NULL DEFAULT 0
);

ALTER TABLE site_upstreams ADD COLUMN probe_path TEXT NOT NULL DEFAULT '';
ALTER TABLE site_upstreams ADD COLUMN probe_codes TEXT NOT NULL DEFAULT '';
ALTER TABLE site_upstreams ADD COLUMN http2 INTEGER NOT NULL DEFAULT 0;
