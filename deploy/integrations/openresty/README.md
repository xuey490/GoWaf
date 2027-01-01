# OpenResty 独立发行包

与 `nginx/` 相同的 `/detect` 接入逻辑，独立目录便于单独分发。

```bash
cd deploy/integrations/openresty
docker compose up -d --build
curl -i http://127.0.0.1:8089/                                   # 200
curl -i "http://127.0.0.1:8089/?q=%3Cscript%3Ealert(1)%3C/script%3E"  # 403
```

文件：`waf.lua`（access 阶段脚本）、`nginx.conf`、`Dockerfile`、`docker-compose.yml`。
