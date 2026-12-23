#!/data/user/0/ai.antigem/files/usr/bin/env bash
set -euo pipefail

CGO_ENABLED=0 go build -ldflags="-s -w -X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=ignore" -o prismx .
chmod +x prismx
echo "Built: ./prismx"

if [[ "${1:-}" == "termux" || "${1:-}" == "arm64" ]]; then
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-s -w -X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=ignore" -o prismx-termux-arm64 .
    chmod +x prismx-termux-arm64
    echo "Built: ./prismx-termux-arm64"
fi
