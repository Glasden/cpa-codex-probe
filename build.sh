#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
VERSION="${VERSION:-0.1.1}"
OUT_DIR="${ROOT_DIR}/dist"
mkdir -p "${OUT_DIR}"

echo "==> Running unit tests..."
(cd "${ROOT_DIR}/plugin" && go test -v -race ./...)

echo "==> Building cpa-codex-probe-v${VERSION}.so inside golang:1.22-bookworm (glibc 2.36 compatible)..."
docker run --rm \
  -v "${ROOT_DIR}/plugin:/src" \
  -v "${OUT_DIR}:/out" \
  -w /src \
  -e CGO_ENABLED=1 \
  -e GOARM64=v8.0 \
  -e CGO_CFLAGS="-march=armv8-a" \
  golang:1.22-bookworm \
  sh -c "go build -trimpath -ldflags='-s -w' -buildmode=c-shared -o /out/cpa-codex-probe-v${VERSION}.so ./cmd/cpa-codex-probe && rm -f /out/cpa-codex-probe-v${VERSION}.h"

ls -lh "${OUT_DIR}/cpa-codex-probe-v${VERSION}.so"
echo "==> Done."
