# Build/test helpers. Run from the repo root (layout modelled on
# prometheus-operator: go.mod at the root, binaries in cmd/, packages in pkg/).

GO        ?= go
BIN      ?= bin/expense-server
MCP_BIN  ?= bin/expense-mcp
ADDR     ?= 127.0.0.1:8080
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK_VERSION ?= v1.9.0

# Local Postgres (compose.yaml). The URLs point at the databases it creates;
# set EXPENSE_DATABASE_URL / EXPENSE_TEST_DATABASE_URL to use another server.
PG_PORT  ?= 5432
export EXPENSE_PG_PORT ?= $(PG_PORT)
export EXPENSE_DATABASE_URL ?= postgres://expense:expense@127.0.0.1:$(PG_PORT)/expense?sslmode=disable
export EXPENSE_TEST_DATABASE_URL ?= postgres://expense:expense@127.0.0.1:$(PG_PORT)/expense_test?sslmode=disable

export GOTOOLCHAIN ?= local
export CGO_ENABLED ?= 0

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help.
	@awk 'BEGIN { FS = ":.*##" } /^[a-zA-Z_-]+:.*##/ { printf "  %-11s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

# The web page's scripts are TypeScript (pkg/web/src). esbuild, pinned as a Go
# tool in go.mod, bundles them into the .js files the server embeds, so
# building needs no Node. The .js files are not committed. esbuild only strips
# the types; `make web-check` checks them. GOOS and GOARCH are cleared because
# esbuild runs on this machine, also when cross-compiling the server.
ESBUILD = GOOS= GOARCH= $(GO) tool esbuild --bundle --format=iife --target=es2022 --charset=utf8 --log-level=warning

.PHONY: web
web: ## Build the web page's scripts from pkg/web/src (TypeScript).
	$(ESBUILD) pkg/web/src/main.ts --outfile=pkg/web/static/app.js
	$(ESBUILD) pkg/web/src/swagger-initializer.ts --outfile=pkg/apidoc/swagger-ui/swagger-initializer.js

.PHONY: web-check
web-check: ## Type-check the web page's TypeScript; needs Node.
	@test -d pkg/web/node_modules || (cd pkg/web && npm ci --no-audit --no-fund)
	cd pkg/web && npm run --silent typecheck

.PHONY: build
build: web ## Build the server binary to $(BIN).
	$(GO) build -o $(BIN) ./cmd/server

.PHONY: build-mcp
build-mcp: ## Build the MCP server (stdio, for LLM clients) to $(MCP_BIN); see docs/mcp.md.
	$(GO) build -o $(MCP_BIN) ./cmd/mcp

.PHONY: run
run: build ## Build, then run the server on $(ADDR) against EXPENSE_DATABASE_URL (make db-up first).
	./$(BIN) -addr $(ADDR)

.PHONY: test
test: web ## Run all tests.
	$(GO) test ./...

.PHONY: test-race
test-race: web ## Run all tests with the race detector (needs cgo and a C compiler).
	CGO_ENABLED=1 $(GO) test -race ./...

.PHONY: e2e
e2e: build ## Run the end-to-end tests (Playwright, e2e/) on $(BIN) against EXPENSE_TEST_DATABASE_URL; needs Node (docs/development.md).
	@test -d e2e/node_modules || (cd e2e && npm ci --no-audit --no-fund)
	cd e2e && E2E_SERVER_BIN=$(CURDIR)/$(BIN) npx playwright test $(E2E_ARGS)

.PHONY: vulncheck
vulncheck: ## Report known vulnerabilities reachable from the code (govulncheck).
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

.PHONY: versions-check
versions-check: ## Fail if the Postgres, Caddy or Go versions written in different files differ.
	dev/check-versions.sh

.PHONY: vet
vet: ## Run go vet.
	$(GO) vet ./...

.PHONY: fmt
fmt: ## Format Go code (gofmt -s -w).
	gofmt -s -w cmd pkg

.PHONY: fmt-check
fmt-check: ## Fail if any Go file is not gofmt-formatted.
	@out="$$(gofmt -s -l cmd pkg)"; if [ -n "$$out" ]; then echo "needs gofmt:"; echo "$$out"; exit 1; fi

.PHONY: lint
lint: ## Run golangci-lint (config in .golangci.yml).
	$(GOLANGCI_LINT) run ./...

# The Caddy version production uses (deploy/lightsail/deploy.sh).
CADDY_IMAGE = $(shell sed -n 's/^CADDY_IMAGE=//p' deploy/lightsail/deploy.sh)

# TLS_MODE=origin needs a certificate: a throwaway one, in bin/caddy-check.
.PHONY: caddy-check
caddy-check: ## Check the Caddyfile in every TLS mode; needs Docker and openssl.
	@mkdir -p bin/caddy-check
	@openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=example.com \
		-keyout bin/caddy-check/origin.key -out bin/caddy-check/origin.pem 2>/dev/null
	@for mode in internal acme origin; do \
		echo "Caddyfile, TLS_MODE=$$mode"; \
		docker run --rm --network none -e SITE_ADDRESS=example.com -e TLS_MODE=$$mode \
			-e TRUSTED_PROXIES=127.0.0.1/32 -e ALLOWED_REMOTES="0.0.0.0/0 ::/0" \
			-v "$(CURDIR)/deploy/lightsail/Caddyfile:/etc/caddy/Caddyfile:ro" \
			-v "$(CURDIR)/bin/caddy-check:/certs:ro" \
			$(CADDY_IMAGE) caddy validate --config /etc/caddy/Caddyfile || exit 1; \
	done

# Tests of the image and of deploy.sh (deploy/lightsail/test, issue #437).
# TEST_IMAGE tests an image that is already built instead of building one.
TEST_IMAGE ?=

.PHONY: image-test
image-test: ## Start the image on Postgres and upgrade from the published one; needs Docker, curl, jq.
	$(if $(TEST_IMAGE),,docker build -t expensetrackr:test .)
	deploy/lightsail/test/image-test.sh smoke $(or $(TEST_IMAGE),expensetrackr:test)
	deploy/lightsail/test/image-test.sh upgrade $(or $(TEST_IMAGE),expensetrackr:test)

.PHONY: retention-test
retention-test: ## Check which database dumps deploy.sh and backup.sh keep; no Docker.
	deploy/lightsail/test/retention-test.sh

# DEPLOY_SCENARIOS picks scenarios (deploy-test.sh --list); empty runs all.
.PHONY: deploy-test
deploy-test: retention-test ## Run deploy.sh with stub images on this Docker; needs ports 80 and 443.
	deploy/lightsail/test/deploy-test.sh $(DEPLOY_SCENARIOS)

.PHONY: check
check: fmt-check vet lint web-check test ## fmt-check + vet + lint + web-check + test.

.PHONY: up
up: ## Build and start the server + Postgres in Docker (compose.yaml); wait until healthy.
	REVISION=$$(git describe --always --abbrev=40 --exclude='*' --dirty 2>/dev/null) docker compose up -d --build --wait

.PHONY: down
down: ## Stop the Docker server and Postgres; data is kept.
	docker compose down

.PHONY: logs
logs: ## Follow the Docker server's logs.
	docker compose logs -f app

.PHONY: db-up
db-up: ## Start the local Postgres (compose.yaml) and wait until it is ready.
	docker compose up -d --wait db

.PHONY: db-down
db-down: ## Stop the local Postgres; its data is kept.
	docker compose down

.PHONY: db-reset
db-reset: ## Stop the local Postgres and DELETE its data volume.
	docker compose down --volumes

.PHONY: db-psql
db-psql: ## Open psql on the local development database.
	docker compose exec db psql -U expense expense

.PHONY: clean
clean: ## Remove build output (bin/ and the built scripts). Never touches the database.
	rm -rf bin pkg/web/static/app.js pkg/apidoc/swagger-ui/swagger-initializer.js
