#!/usr/bin/env bash
# YoFut Standards 本地总验收脚本（Linux/macOS）
set -euo pipefail
export GOTOOLCHAIN=local
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

step() {
  echo "== $1 =="
  shift
  "$@"
}

if [ -n "$(gofmt -l cmd internal tests examples)" ]; then
  echo "FAIL: gofmt"
  gofmt -l cmd internal tests examples
  exit 2
fi
step "go test" go test ./... -count=1
step "go vet" go vet ./...
step "go build" go build -o yofut ./cmd/yofut
step "docs check" ./yofut docs check
step "version" ./yofut version
step "rules" bash -c './yofut rules >/dev/null'
step "explain" bash -c './yofut explain YF-GO-009 >/dev/null'
step "compatibility check" bash -c './yofut compatibility check >/dev/null'
step "package" go run ./cmd/yofut-package -root . -out .tmp_overnight/m6.2-dist -version 0.6.2-dev
step "verify" go run ./cmd/yofut-package -verify-only -out .tmp_overnight/m6.2-dist

echo "== Linux 归档冒烟（中文空格路径）=="
SMOKE_ROOT="$(mktemp -d "/tmp/yofut 验收 冒烟.XXXXXX")"
SMOKE_PROJ="$(mktemp -d "/tmp/yofut 验收 项目.XXXXXX")"
trap 'rm -rf "$SMOKE_ROOT" "$SMOKE_PROJ"' EXIT
tar -xzf .tmp_overnight/m6.2-dist/yofut_0.6.2-dev_linux_amd64.tar.gz -C "$SMOKE_ROOT"
test -x "$SMOKE_ROOT/yofut"
"$SMOKE_ROOT/yofut" version >/dev/null
"$SMOKE_ROOT/yofut" rules >/dev/null
printf 'module example.com/smoke\n\ngo 1.22\n' > "$SMOKE_PROJ/go.mod"
printf 'package service\n\nfunc Serve() error { return nil }\n' > "$SMOKE_PROJ/service.go"
"$SMOKE_ROOT/yofut" init --preset starter-go --root "$SMOKE_PROJ" >/dev/null
"$SMOKE_ROOT/yofut" doctor --root "$SMOKE_PROJ" >/dev/null
"$SMOKE_ROOT/yofut" check --ci --frozen --format json --root "$SMOKE_PROJ" >/dev/null
"$SMOKE_ROOT/yofut" check --mode basic --format json --root "$SMOKE_PROJ" >/dev/null
"$SMOKE_ROOT/yofut" doctor --deep --mode auto --format json --root "$SMOKE_PROJ" >/dev/null
echo "LINUX_SMOKE_OK"
echo "ACCEPTANCE_OK"