#!/usr/bin/env bash
# Audit: no code path may launch powershell / pwsh.
set -uo pipefail
cd "$(dirname "$0")/.."
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"
fail=0

echo "== 1. project Go code: no process launch of powershell/pwsh, no Wails notifications =="
if grep -rniE --include='*.go' 'exec\.Command(Context)?\([^)]*(powershell|pwsh)|StartProcess\([^)]*(powershell|pwsh)|SendNotification|InitializeNotifications' . ; then
  fail=1
else
  echo "ok"
fi

echo "== 2. Go dependencies compiled into the Windows build =="
# Allowlist: git.sr.ht/~jackmordaunt/go-toast contains a PowerShell fallback for toast
# notifications. Wails v2.17 bypasses it (pushToast -> wintoast.Push, WinRT only) and it is
# reachable only through runtime.SendNotification*, which check 1 forbids in this project.
dirs=$(GOOS=windows GOARCH=amd64 go list -deps -f '{{if not .Standard}}{{.Dir}}{{end}}' . | sort -u)
hits=""
for d in $dirs; do
  case "$d" in "$PWD"|"$PWD"/*|*go-toast*) continue;; esac
  h=$(grep -liE 'exec\.Command[^)]*(powershell|pwsh)|"(powershell|pwsh)(\.exe)?"' "$d"/*.go 2>/dev/null | grep -v '_test.go' || true)
  [ -n "$h" ] && hits="$hits$h"$'\n'
done
if [ -n "$hits" ]; then
  echo "$hits"
  fail=1
else
  echo "ok (go-toast allowlisted, see comment)"
fi

echo "== 3. strings in build/bin/superTer.exe outside go-toast and superTer's own guard (warning only) =="
if [ -f build/bin/superTer.exe ]; then
  grep -a -o -iE '.{0,40}(powershell|pwsh)(\.exe)?.{0,40}' build/bin/superTer.exe | grep -a -viE 'toast|检测到|alertEl|PowershellPreferred' | sort -u | head -20 || true
else
  echo "exe not built yet"
fi

exit $fail
