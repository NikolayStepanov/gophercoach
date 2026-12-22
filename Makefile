GO ?= go
GOLANGCI ?= golangci-lint
PROJECT_CONFIG := golangci.yml
GO_ENV := . scripts/env.sh &&

.PHONY: all check lint fmt vet test vuln build run-server run-maxbot \
	dev-up dev-down smoke screenshots \
	docker-build docker-up docker-down docker-logs clean

all: check

check:
	bash scripts/check.sh

lint:
	$(GO_ENV) $(GOLANGCI) run --config $(PROJECT_CONFIG) ./...

fmt:
	gofumpt -w cmd internal

vet:
	$(GO_ENV) $(GO) vet ./...

test:
	$(GO_ENV) $(GO) test -race -cover ./...

vuln: build
	$(GO_ENV) govulncheck -mode=binary bin/server
	$(GO_ENV) govulncheck -mode=binary bin/maxbot

build:
	mkdir -p bin
	$(GO_ENV) CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o bin/server ./cmd/server
	$(GO_ENV) CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o bin/maxbot ./cmd/maxbot

run-server:
	$(GO_ENV) $(GO) run ./cmd/server

run-maxbot:
	$(GO_ENV) $(GO) run ./cmd/maxbot

dev-up:
	bash scripts/dev-up.sh

dev-down:
	bash scripts/dev-down.sh --dir "$(GOPHERCOACH_DEV_DIR)"

smoke:
	bash scripts/smoke.sh

screenshots:
	bash scripts/screenshot.sh

docker-build:
	docker compose build

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f

clean:
	rm -rf bin coverage.out coverage.html
