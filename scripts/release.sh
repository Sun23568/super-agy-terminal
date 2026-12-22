#!/usr/bin/env bash
# Validate, tag, and push a superTer release to trigger GitHub Actions auto-release.
# Usage: ./scripts/release.sh 0.2.0 [--dry-run]
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="$HOME/.local/bin:$HOME/.local/go/bin:$HOME/go/bin:/opt/node-agentdeck/bin:$PATH"

RAW_VER="${1:-}"
DRY_RUN="${2:-}"
if [[ ! "$RAW_VER" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "用法: ./scripts/release.sh <MAJOR.MINOR.PATCH> [--dry-run]" >&2
  exit 2
fi
VERSION="${RAW_VER#v}"
TAG="v${VERSION}"

if [ -n "$(git status --porcelain)" ]; then
  echo "工作区存在未提交改动，请先提交或清理后再发版。" >&2
  exit 1
fi
if git rev-parse "$TAG" >/dev/null 2>&1; then
  echo "本地标签 ${TAG} 已存在。" >&2
  exit 1
fi

echo "== 1. 运行前端单测与构建 =="
npm --prefix frontend test
npm --prefix frontend run build

echo "== 2. 运行 Go 单测与零 PowerShell 审计 =="
go test ./...
bash scripts/check-no-powershell.sh

if [ "$DRY_RUN" = "--dry-run" ]; then
  echo "演练通过：准备创建并推送标签 ${TAG}"
  exit 0
fi

echo "== 3. 创建并推送标签 ${TAG} =="
git tag -a "$TAG" -m "superTer ${TAG}"
git push origin "$TAG"
echo "已推送 ${TAG}，GitHub Actions 将自动编译、签名并发布 Release。"
