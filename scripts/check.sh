#!/usr/bin/env bash
set -euo pipefail

# Windows make (MSYS2/MinGW) strips USERPROFILE and LocalAppData from child processes.
# Restore Go cache paths from HOME so both `make check` and `bash scripts/check.sh` work.
to_native_path() {
  if command -v cygpath >/dev/null 2>&1; then
    cygpath -m "$1"
  else
    printf '%s' "$1"
  fi
}

if [ -z "${TEMP:-}" ] && [ -d "$HOME/AppData/Local/Temp" ]; then
  export TEMP="$(to_native_path "$HOME/AppData/Local/Temp")"
  export TMP="$TEMP"
fi
if [ -z "${GOPATH:-}" ]; then
  export GOPATH="$(to_native_path "$HOME/go")"
fi
if [ -z "${GOMODCACHE:-}" ]; then
  export GOMODCACHE="$GOPATH/pkg/mod"
fi
if [ -z "${GOCACHE:-}" ]; then
  export GOCACHE="$(to_native_path "$HOME/.cache/go-build")"
fi
if [ -z "${GOLANGCI_LINT_CACHE:-}" ]; then
  export GOLANGCI_LINT_CACHE="$GOCACHE/golangci-lint"
fi

echo "==> Checking formatting (gofumpt)"
unformatted=$(gofumpt -l .)
if [ -n "$unformatted" ]; then
  echo "The following files are not formatted with gofumpt:"
  echo "$unformatted"
  echo "Run 'make fmt' to fix."
  exit 1
fi

echo "==> Verifying linter configs"
golangci-lint config verify --config golangci.yml
golangci-lint config verify --config configs/student_golangci.yml

echo "==> Running project linters (golangci.yml)"
golangci-lint run --config golangci.yml ./...

echo "==> Running go vet"
go vet ./...

echo "==> Running tests with race detector"
go test -race -cover ./...

echo "==> Checking vulnerabilities (govulncheck -mode=binary)"
# Source mode in govulncheck v1.11.0 (x/tools v0.54.0) fails to type-check the Go 1.27 stdlib;
# binary mode scans the exact release artifacts built with the same flags as Dockerfile.
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/server ./cmd/server
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/maxbot ./cmd/maxbot
govulncheck -mode=binary bin/server
govulncheck -mode=binary bin/maxbot

echo "All checks passed."
