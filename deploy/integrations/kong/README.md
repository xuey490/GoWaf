# Kong 3.x（DB-less）接入

`kong.yml` 通过 `pre-function` 插件在 `access` 阶段调用 GoWAF `/check`：
403/401 时 `kong.response.exit` 直接拦截，其余放行到后端；检测引擎不可达时 fail-open。

```bash
cd deploy/integrations/kong
docker compose up -d
curl -i http://127.0.0.1:8000/                                        # 200
curl -i "http://127.0.0.1:8000/?q=%3Cscript%3Ealert(1)%3C/script%3E"  # 403
```

说明：`/check` 不读取请求体（Kong 侧可改用 `/detect` + `kong.request.get_raw_body()` 实现 body 检测，
需要为 pre-function 增加读取 body 的逻辑并注意 `client_body_buffer_size`）。
