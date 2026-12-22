#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
. "$SCRIPT_DIR/env.sh"

echo "==> Checking formatting (gofumpt)"
unformatted=$(gofumpt -l cmd internal)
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
