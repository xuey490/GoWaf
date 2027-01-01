-- 运行时插件系统：受限 Lua 脚本，事件落库后异步触发（不进入数据面热路径）。
-- 权限模型：permissions 逗号串（log/ban/http）；http_hosts 为 http 权限的主机白名单。
CREATE TABLE plugins (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  name        TEXT    NOT NULL UNIQUE,
  description TEXT    NOT NULL DEFAULT '',
  script      TEXT    NOT NULL,
  enabled     INTEGER NOT NULL DEFAULT 0,
  permissions TEXT    NOT NULL DEFAULT 'log',
  http_hosts  TEXT    NOT NULL DEFAULT '',
  timeout_ms  INTEGER NOT NULL DEFAULT 300,
  run_count   INTEGER NOT NULL DEFAULT 0,
  error_count INTEGER NOT NULL DEFAULT 0,
  ban_count   INTEGER NOT NULL DEFAULT 0,
  last_error  TEXT    NOT NULL DEFAULT '',
  last_run_at INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);
