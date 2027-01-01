# Nginx / OpenResty 接入（含请求体检测）

`waf_detect.lua` 在 `access` 阶段把请求（方法/路径/查询串/请求体/请求头）POST 到
GoWAF `/detect`，`block/ban/challenge` 返回 403，`pass` 放行并缓存 60 秒（无 query 时）。

```bash
cd deploy/integrations/nginx
docker compose up -d --build
curl -i http://127.0.0.1:8088/                                        # 200
curl -i "http://127.0.0.1:8088/?id=1%20union%20select%201,2,3"        # 403
curl -i -X POST http://127.0.0.1:8088/ --data 'q=<script>alert(1)</script>'  # 403（body 也检测）
```

环境变量：`WAF_URL`（默认 `http://127.0.0.1:8020`）、`WAF_TOKEN`（对应 `server.detect_token`）。
依赖：`lua-resty-http`（Dockerfile 里 `opm get pintsized/lua-resty-http`）。
非 Docker 场景把 `waf_detect.lua` 放到 `/etc/nginx/waf_detect.lua`，参照 `nginx.conf.example` 配置 `access_by_lua_file`。
