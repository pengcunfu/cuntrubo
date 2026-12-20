#!/usr/bin/env bash
# 构建全部产物：Windows 桌面版 + Windows/Linux CLI
# 用法: ./scripts/build-all.sh   (在 Git Bash / Linux 下运行)
set -euo pipefail
cd "$(dirname "$0")/.."

TAGS="with_quic,with_utls,with_clash_api"
mkdir -p bin

echo "==> 构建 CLI (Windows)"
go build -tags "$TAGS" -o bin/cuntrubo-cli.exe ./cmd/cuntrubo-cli/

echo "==> 构建 CLI (Linux amd64)"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -tags "$TAGS" -o bin/cuntrubo-cli-linux-amd64 ./cmd/cuntrubo-cli/

echo "==> 构建 CLI (Linux arm64)"
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -tags "$TAGS" -o bin/cuntrubo-cli-linux-arm64 ./cmd/cuntrubo-cli/

echo "==> 构建桌面版 (Windows, Wails)"
"$(go env GOPATH)/bin/wails" build -tags "$TAGS"

echo
echo "完成："
ls -la bin/ build/bin/
