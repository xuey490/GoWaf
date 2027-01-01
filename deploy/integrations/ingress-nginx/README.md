# Kubernetes ingress-nginx 接入

`manifests.yaml` 包含：Namespace、GoWAF 配置 ConfigMap、GoWAF Deployment/Service（检测端口 8020）、
演示后端与 Ingress（`auth-url` 指向 `/check`，`auth-snippet` 注入 `X-Forwarded-*` 与令牌）。

```bash
# 1. 构建镜像（仓库根目录）
docker build -t gowaf:local .
# 2. 部署（集群需已安装 ingress-nginx 且支持 auth-snippet）
kubectl apply -f manifests.yaml
# 3. 验证（按集群 ingress 地址解析 demo.local）
curl -i -H "Host: demo.local" http://<ingress-ip>/                                # 200
curl -i -H "Host: demo.local" "http://<ingress-ip>/?q=%3Cscript%3Ealert(1)%3C/script%3E"  # 403
```

说明：ingress-nginx 的 `auth-url` 不转发请求体；需要 body 检测请使用 OpenResty/Kong 的 `/detect` 形态。
