#!/usr/bin/env bash
# 网关集成发行包校验脚本：
#   bash verify.sh                 # 文件完整性 + YAML 语法 + docker compose config（有 docker 时）
#   bash verify.sh --smoke nginx   # 起 nginx demo 做 200/403 真实冒烟（需 Docker）
set -euo pipefail
cd "$(dirname "$0")"

SMOKE=""
if [ "${1:-}" = "--smoke" ]; then SMOKE="${2:-nginx}"; fi

need() { [ -f "$1" ] || { echo "缺少文件: $1"; exit 1; }; }
for f in gowaf-detect.yaml README.md nginx/waf_detect.lua nginx/nginx.conf nginx/docker-compose.yml \
         openresty/waf.lua openresty/nginx.conf openresty/docker-compose.yml \
         kong/kong.yml kong/docker-compose.yml traefik/dynamic.yml traefik/docker-compose.yml \
         ingress-nginx/manifests.yaml; do need "$f"; done
echo "[ok] 发行包文件齐全"

# YAML 语法检查（python 可用时）
if command -v python >/dev/null 2>&1; then
  python - <<'PY' || { echo "YAML 语法检查失败"; exit 1; }
import sys
try:
    import yaml
except Exception:
    sys.exit(0)
import glob
for p in ["gowaf-detect.yaml","nginx/docker-compose.yml","openresty/docker-compose.yml","kong/kong.yml","kong/docker-compose.yml","traefik/dynamic.yml","traefik/docker-compose.yml","ingress-nginx/manifests.yaml"]:
    list(yaml.safe_load_all(open(p,encoding="utf-8")))
print("[ok] YAML 语法通过")
PY
fi

if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  for d in nginx openresty kong traefik; do
    (cd "$d" && docker compose config -q) && echo "[ok] $d compose 配置合法"
  done
  if [ -n "$SMOKE" ]; then
    case "$SMOKE" in nginx) PORT=8088;; openresty) PORT=8089;; kong) PORT=8000;; traefik) PORT=8081;; *) echo "未知 smoke 目标: $SMOKE"; exit 1;; esac
    (cd "$SMOKE" && docker compose up -d --build)
    echo "等待网关就绪..."
    for i in $(seq 1 30); do curl -fsS -o /dev/null "http://127.0.0.1:$PORT/" && break; sleep 2; done
    code_clean=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/")
    code_attack=$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/?id=1%20union%20select%201,2,3")
    echo "clean=$code_clean attack=$code_attack（期望 200 / 403）"
    (cd "$SMOKE" && docker compose down -v) || true
    [ "$code_clean" = "200" ] && [ "$code_attack" = "403" ] || { echo "冒烟失败"; exit 1; }
    echo "[ok] $SMOKE 冒烟通过"
  fi
else
  echo "[skip] 本机无可用 Docker，跳过 compose 校验与冒烟"
fi
