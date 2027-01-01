# 官方示例插件（Lua 沙箱）

这些脚本在首次启动且 `plugins` 表为空时以**禁用状态**写入数据库，可在控制台/API 审阅后启用。
脚本每次事件到达执行一次（过程式），运行在受限沙箱：无 `os`/`io`/`require`/`loadfile`，
有执行超时（默认 300ms），能力由插件权限（`log`/`ban`/`http`）与 `http_hosts` 白名单控制。

| 文件 | 权限 | 作用 |
|---|---|---|
| `auto-ban-scanner.lua` | `log,ban` | 同一 IP 10 分钟内 5 次高危拦截 → 封禁 1 小时 |
| `brute-force.lua` | `log,ban` | 登录路径 60 秒内 10 次 401/403 → 封禁 30 分钟 |
| `geo-block.lua` | `log,ban` | 指定国家代码请求直接封禁（示例清单：KP） |
| `notify-webhook.lua` | `log,http` | 高危拦截外发 JSON Webhook（需配置 `http_hosts`） |
| `rate-anomaly.lua` | `log,ban` | 单 IP 每分钟 >300 事件 → 封禁 10 分钟 |

## 脚本可用 API

- 全局 `event`：`ts / site / client_ip / country / method / host / path / query / status / action / score / categories / rule_ids / ua / referer / req_id / latency_us`
- 全局表 `waf`：
  - `waf.log(level, msg)`（level: info/warn/error）
  - `waf.ban(ip, ttl_seconds, reason)` → `ok, err`
  - `waf.ban_site(ip, site, ttl_seconds, reason)` → `ok, err`
  - `waf.unban(ip)` → `ok, err`
  - `waf.http_get(url[, headers])` / `waf.http_post(url, body[, headers])` → `body, status, err`（仅白名单主机、禁止私网/回环、不跟随重定向）
  - `waf.kv_get(key)` / `waf.kv_set(key, val, ttl_seconds)` / `waf.kv_incr(key, ttl_seconds)` / `waf.kv_del(key)`（进程内 KV，重启清空，单插件上限 4096 键）
  - `waf.json_escape(s)` / `waf.now()`

管理接口与使用说明见 `docs/插件系统-使用指南.md`。
