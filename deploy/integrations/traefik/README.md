# Traefik v3 接入（forwardAuth）

`dynamic.yml` 定义 `forwardAuth` 中间件指向 `http://gowaf:8020/check`：
2xx 放行、403 拦截、401 表示 challenge；响应头透传 `X-WAF-Action` / `X-WAF-Score`。

```bash
cd deploy/integrations/traefik
docker compose up -d
curl -i http://127.0.0.1:8081/                                        # 200
curl -i "http://127.0.0.1:8081/?q=%3Cscript%3Ealert(1)%3C/script%3E"  # 403
```

说明：Traefik `forwardAuth` 默认不转发请求体；GoWAF `/check` 只检测方法/路径/查询串/请求头。
