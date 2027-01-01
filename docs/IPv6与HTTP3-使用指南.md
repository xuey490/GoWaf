# IPv6 一键开启与 HTTP/3（QUIC）使用指南

> 对应《开源WAF多维度对比报告-2026-12》第十一章第 9 项。

## 一、IPv6 一键开启（install.sh / install.ps1）

GoWAF 默认只监听 IPv4（不同发行版 `net.ipv6.bindv6only` 默认值不同，盲目绑定 `::` 可能抢端口）。
新增 `ipv6` 子命令，一条命令完成：写配置 → 校验 → 放行防火墙 → 重启 → `[::1]` 回环自检（失败自动回滚）。

```bash
# Linux
./install.sh ipv6 status     # 查看内核支持/v6only/当前配置/[::1] 自检
./install.sh ipv6 on         # 开启 listen_v6="[::]:80" + tls_listen_v6="[::]:443"（若已接管 443）
./install.sh ipv6 off        # 关闭并移除两行配置
```

```powershell
# Windows（管理员 PowerShell）
.\install.ps1 ipv6 -Ipv6Action status
.\install.ps1 ipv6 -Ipv6Action on
.\install.ps1 ipv6 -Ipv6Action off
```

实现细节：
- 配置编辑幂等：已有 `listen_v6/tls_listen_v6` 则更新值，不重复插入；`tls_listen: ""`（未接管 443）时不写 `tls_listen_v6`；
- 示例配置（`deploy/config.example.yaml` 等）自带空值占位行 `listen_v6: ""` / `tls_listen_v6: ""`，视为未启用：`ipv6 status` 只把非空值算作已开启，`ipv6 on` 会原地改写占位行；
- 防火墙：Linux 按 `ufw`（`allow 80/tcp`，ufw 默认同时放行 v6）/`firewalld`（`--add-port`）/`ip6tables` 自适应；
  Windows 新增 `GoWAF-IPv6-TCP-80/443` 入站规则；
- 回滚：`gowaf -t` 校验失败或 `[::1]:80` 无 HTTP 响应时自动恢复备份并重启；
- 提醒：引擎 vhost 里的 `listen [::]:80/443` 在 `install` 时已注释，避免与 WAF 抢端口；如被面板改回，`resync`/手工注释。

手工配置等价写法（`config.yaml`）：

```yaml
server:
  listen_v6: "[::]:80"
  tls_listen_v6: "[::]:443"   # 仅当 tls.enabled=true 且接管 443
```

## 二、HTTP/3（QUIC）可选支持

```yaml
server:
  listen_h3: "0.0.0.0:443"   # UDP；要求 tls.enabled=true（QUIC 强制 TLS1.3）
```

行为：
- 复用 HTTPS 证书管理器（`HTTP3TLSConfig()`：同一证书回调/套件，ALPN 仅 `h3`）；
- 与 TCP 数据面**共用同一 Handler**：检测、限流、封禁、策略、缓存等全部逻辑一致；
- HTTPS 响应自动带 `Alt-Svc: h3=":<port>"; ma=86400`，浏览器/客户端自动升级；
- 独立 UDP 监听，启动时同步绑定（端口占用会直接启动失败，不会静默降级）；
- 关闭：删除 `listen_h3` 即可（默认关闭，不影响既有部署）。

边界（诚实口径）：
- **JA4 指纹不覆盖 HTTP/3 连接**（QUIC 无 TCP 握手，当前 JA4 采集在 TCP TLS Listener 层），事件 `ja4` 字段为空；
- 未做 0-RTT（`Allow0RTT=false`，避免重放风险）；
- HTTP/3 连接复用与限流按既有逻辑基于源 IP，无需额外配置。

验证：
```bash
go test ./internal/app -run 'TestHTTP3ServerRoundTrip|TestH3AltSvc' -count=1   # 真实 QUIC 往返（http3 客户端）
# 线上可用支持 HTTP/3 的客户端验证：
curl --http3 -sI https://your-domain/ | grep -i alt-svc
```

配置校验：`gowaf -t -c config.yaml` 会拒绝「配置了 `listen_h3` 但 `tls.enabled=false`」或非法地址。
