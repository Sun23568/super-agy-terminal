#!/usr/bin/env bash
# Cross-compile superTer.exe for Windows from WSL.
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"
wails build -platform windows/amd64 -skipbindings -webview2 error -clean -o superTer.exe
ls -la build/bin/superTer.exe
