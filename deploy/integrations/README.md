# 网关集成成套发行包（GoWAF 作为独立检测引擎）

GoWAF 可脱离「接管 80/443」形态，以独立检测 API 接入现有网关：

| 端点 | 协议 | 适用网关 | 请求体检测 |
|---|---|---|---|
| `POST /detect` | JSON（method/host/path/query/body/headers） | nginx/OpenResty、Kong（pre-function）、自研网关 | ✅ 完整 |
| `GET/POST /check` | auth_request / forwardAuth（`X-Forwarded-*` 头） | Traefik、ingress-nginx、nginx auth_request | ❌ 仅方法/路径/查询串/头 |

启用方式（`config.yaml`）：

```yaml
server:
  detect_listen: "0.0.0.0:8020"
  detect_token: "change-me"     # 请求头 X-WAF-Token 或 Authorization: Bearer
```

## 发行包清单

| 目录 | 网关 | 接入方式 | 端口（demo） | 一键启动 |
|---|---|---|---|---|
| `nginx/` | Nginx（OpenResty） | `access_by_lua_file` 调 `/detect`（含请求体） | 8088 | `docker compose up -d --build` |
| `openresty/` | OpenResty | 独立发行包（同上） | 8089 | 同上 |
| `kong/` | Kong 3.x（DB-less） | `pre-function` 调 `/check` | 8000 | 同上 |
| `traefik/` | Traefik v3 | `forwardAuth` 调 `/check` | 8081 | 同上 |
| `ingress-nginx/` | Kubernetes ingress-nginx | `auth-url` 调 `/check` + `auth-snippet` | — | `kubectl apply -f manifests.yaml` |

共用配置：`gowaf-detect.yaml`（只开检测 API 与必要控制面，`engine.mode=protect`）。
镜像：各 demo 的 `docker-compose.yml` 直接 `build` 仓库根目录 `Dockerfile`（需 Docker 联网拉基础镜像）。

## 快速验证

```bash
# 语法/文件检查（无需 Docker）
bash deploy/integrations/verify.sh

# 若本机有 Docker：起 nginx demo 做真实 200/403 冒烟
bash deploy/integrations/verify.sh --smoke nginx
```

每个目录的 `README.md` 有该网关的独立说明与手动验证命令。
