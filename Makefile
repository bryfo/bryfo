SHELL := /bin/bash
.DEFAULT_GOAL := help

GO ?= go
PNPM ?= pnpm
FLUTTER ?= flutter
PYTHON ?= python3
DOCKER_COMPOSE ?= docker compose
GOFLAGS ?= -p=4
VITEST_WORKERS ?= 2
BIN_OUT ?= bin/bryfo
DEV_DATABASE_URL ?= postgres://bryfo:bryfo-dev-password@127.0.0.1:5432/bryfo?sslmode=disable
DEV_REDIS_ADDR ?= 127.0.0.1:6379
DEV_ENC_KEYS ?= 1:ZGV2LWxvY2FsLW9ubHktMzItYnl0ZS1hZXMta2V5LTE=

.PHONY: help dev-infra dev-infra-down dev-backend dev-frontend lint test test-race build \
	client-analyze client-test build-sidecar build-mobilecore-aar client-linux \
	client-android-debug client-android-release client-icons \
	migrate-status migrate-dry-run e2e e2e-install backup restore clean

help: ## Show available developer targets
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n\nTargets:\n"} /^[a-zA-Z0-9_-]+:.*?##/ { printf "  \033[36m%-22s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

dev-infra: ## Start local Postgres (pgvector) and Valkey via docker-compose.dev.yml
	$(DOCKER_COMPOSE) -f deploy/docker-compose.dev.yml up -d

dev-infra-down: ## Stop local dev infrastructure containers
	$(DOCKER_COMPOSE) -f deploy/docker-compose.dev.yml down

dev-backend: ## Run Go backend API + Worker locally (uses docker-compose.dev.yml defaults if .env is absent)
	cd backend && \
		DATABASE_URL="$${DATABASE_URL:-$(DEV_DATABASE_URL)}" \
		REDIS_ADDR="$${REDIS_ADDR:-$(DEV_REDIS_ADDR)}" \
		CREDENTIALS_ENCRYPTION_KEYS="$${CREDENTIALS_ENCRYPTION_KEYS:-$(DEV_ENC_KEYS)}" \
		$(GO) run ./cmd/bryfo

dev-frontend: ## Run Vite frontend dev server on :5173
	cd web && $(PNPM) dev

lint: ## Run Go vet and web TypeScript typecheck
	cd backend && $(GO) vet ./...
	cd web && $(PNPM) exec tsc -b

test: ## Run Go unit tests and frontend Vitest suite
	cd backend && GOFLAGS="$(GOFLAGS)" $(GO) test ./...
	cd web && $(PNPM) exec vitest run --maxWorkers=$(VITEST_WORKERS)

test-race: ## Run Go test suite with the race detector
	cd backend && GOFLAGS="$(GOFLAGS)" $(GO) test -race -count=1 ./...

build: ## Build frontend assets and Go binary to bin/bryfo
	cd web && $(PNPM) build
	@mkdir -p $(dir $(BIN_OUT))
	cd backend && CGO_ENABLED=0 GOFLAGS="$(GOFLAGS)" $(GO) build -o ../$(BIN_OUT) ./cmd/bryfo

client-analyze: ## Run Flutter static analysis for the unified client (client/)
	cd client && $(FLUTTER) analyze

client-test: ## Run Flutter widget and unit tests for client/
	cd client && $(FLUTTER) test

build-sidecar: ## Build pure-Go local_lite desktop sidecar to client/build/sidecar/
	node client/scripts/build-sidecar.mjs

build-mobilecore-aar: ## Build pure-API mobilecore.aar (no web-dist) into client/android/app/libs/
	bash client/scripts/build-mobilecore-aar.sh

client-linux: build-sidecar ## Build Go sidecar and Flutter Linux release bundle
	cd client && $(FLUTTER) build linux --release

client-android-debug: ## Build Android arm64 debug APK via Flutter
	cd client && $(FLUTTER) build apk --debug --target-platform android-arm64

client-android-release: ## Build Android split-per-ABI release APKs via Flutter
	cd client && $(FLUTTER) build apk --release --split-per-abi --target-platform android-arm64,android-x64

client-icons: ## Regenerate cross-platform Flutter app icons from client/assets/icons/
	$(PYTHON) client/scripts/generate-icons.py

migrate-status: ## Show database migration status and checksum verification
	cd backend && \
		DATABASE_URL="$${DATABASE_URL:-$(DEV_DATABASE_URL)}" \
		CREDENTIALS_ENCRYPTION_KEYS="$${CREDENTIALS_ENCRYPTION_KEYS:-$(DEV_ENC_KEYS)}" \
		$(GO) run ./cmd/bryfo migrate --status

migrate-dry-run: ## Preview pending SQL migrations without applying changes
	cd backend && \
		DATABASE_URL="$${DATABASE_URL:-$(DEV_DATABASE_URL)}" \
		CREDENTIALS_ENCRYPTION_KEYS="$${CREDENTIALS_ENCRYPTION_KEYS:-$(DEV_ENC_KEYS)}" \
		$(GO) run ./cmd/bryfo migrate --dry-run

e2e-install: ## Install web dependencies without downloading Playwright browsers
	cd web && PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 $(PNPM) install

e2e: ## Run Playwright end-to-end tests
	cd web && $(PNPM) exec playwright test

backup: ## Run encrypted backup script using deploy/.env settings
	./scripts/backup.sh

restore: ## Dry-run restore verification (usage: make restore BACKUP=/path/to/archive)
	@test -n "$(BACKUP)" || (echo "Usage: make restore BACKUP=/path/to/backup-archive" >&2; exit 1)
	./scripts/restore.sh --dry-run "$(BACKUP)"

clean: ## Remove built backend binary, web dist, and Flutter build outputs
	rm -rf bin web/dist client/build
