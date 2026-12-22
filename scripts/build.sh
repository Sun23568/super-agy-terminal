#!/usr/bin/env bash
# Cross-compile superTer.exe for Windows from WSL.
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"

VERSION="${SUPERTER_VERSION:-}"
if [ -z "$VERSION" ]; then
  if TAG="$(git describe --tags --exact-match 2>/dev/null || true)" && [[ "$TAG" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+([+-].*)?$ ]]; then
    VERSION="${TAG#v}"
  else
    VERSION="dev"
  fi
fi
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

LDFLAGS="-X superter/internal/version.Version=${VERSION} -X superter/internal/version.Commit=${COMMIT} -X superter/internal/version.BuildTime=${BUILD_TIME}"
if [ -n "${SUPERTER_UPDATE_KEY_ID:-}" ] && [ -n "${SUPERTER_UPDATE_PUBLIC_KEY:-}" ]; then
  LDFLAGS="${LDFLAGS} -X superter/internal/updater.DefaultKeyID=${SUPERTER_UPDATE_KEY_ID} -X superter/internal/updater.DefaultPublicKey=${SUPERTER_UPDATE_PUBLIC_KEY}"
fi

wails build -platform windows/amd64 -skipbindings -webview2 error -clean -ldflags "${LDFLAGS}" -o superTer.exe
ls -la build/bin/superTer.exe
