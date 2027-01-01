#!/usr/bin/env bash
# 外部公开样本基线：下载 OWASP CRS 官方回归测试集，转换为 bench 样本并跑分。
# 产物：.cache/external-bench/（样本）与 .cache/external-report.json（报告）。
# 仅报告不阻断：本脚本由 CI bench-external job 以 continue-on-error 调用，
# 本地可直接 `bash scripts/fetch-external-samples.sh` 复现。
set -euo pipefail
cd "$(dirname "$0")/.."

CRS_VERSION="${CRS_VERSION:-v4.31.0}"
MKDIR_P() { mkdir -p "$1"; }
MKDIR_P .cache
CRS_DIR=".cache/crs-tests"
TARBALL=".cache/coreruleset-$CRS_VERSION.tar.gz"

if [ ! -d "$CRS_DIR" ]; then
  echo "==> 下载 coreruleset $CRS_VERSION"
  curl -sSL --fail -o "$TARBALL" \
    "https://codeload.github.com/coreruleset/coreruleset/tar.gz/refs/tags/$CRS_VERSION"
  rm -rf .cache/extract
  MKDIR_P .cache/extract
  tar -xzf "$TARBALL" -C .cache/extract
  mv .cache/extract/coreruleset-*/tests/regression/tests "$CRS_DIR"
  rm -rf .cache/extract "$TARBALL"
fi

echo "==> 转换 go-ftw 用例为 bench 样本"
rm -rf .cache/external-bench
go run ./tools/bench -ftw-src "$CRS_DIR" -ftw-out .cache/external-bench

echo "==> 跑外部基线"
go run ./tools/bench -dir .cache/external-bench -threshold 30 -report .cache/external-report.json

echo "==> 完成：报告见 .cache/external-report.json"
