#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
VERSION="${VERSION:-0.1.1}"
SO_SRC="${ROOT_DIR}/dist/cpa-codex-probe-v${VERSION}.so"
PLUGIN_DIR="/opt/cpa/plugins"
SO_DST_DIR="${PLUGIN_DIR}/linux/arm64"

if [[ ! -f "${SO_SRC}" ]]; then
  echo "Missing ${SO_SRC}. Run ./build.sh first." >&2
  exit 1
fi

echo "==> Installing plugin binary to ${SO_DST_DIR}/..."
sudo -n mkdir -p "${SO_DST_DIR}"
sudo -n install -m 0755 -o root -g root "${SO_SRC}" "${SO_DST_DIR}/cpa-codex-probe-v${VERSION}.so"
ls -lh "${SO_DST_DIR}/cpa-codex-probe-v${VERSION}.so"
echo "==> Installed. Ensure plugins.configs.cpa-codex-probe.enabled is true in /opt/cpa/config.yaml."
