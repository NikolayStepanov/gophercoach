GO ?= go
GOLANGCI ?= golangci-lint
PROJECT_CONFIG := golangci.yml

.PHONY: all check lint fmt vet test vuln build run-server run-maxbot \
	docker-build docker-up docker-down docker-logs clean

all: check

check:
	bash scripts/check.sh

lint:
	$(GOLANGCI) run --config $(PROJECT_CONFIG) ./...

fmt:
	gofumpt -w .

vet:
	$(GO) vet ./...

test:
	$(GO) test -race -cover ./...

vuln: build
	govulncheck -mode=binary bin/server
	govulncheck -mode=binary bin/maxbot

build:
	mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o bin/server ./cmd/server
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o bin/maxbot ./cmd/maxbot

run-server:
	$(GO) run ./cmd/server

run-maxbot:
	$(GO) run ./cmd/maxbot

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
