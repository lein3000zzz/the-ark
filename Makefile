GO            ?= go
GOLANGCI_LINT ?= golangci-lint
SQLC          ?= sqlc
NPM           ?= npm

API_SPEC    := api/openapi.json
BUILDINFO   := github.com/lein3000zzz/the-ark/internal/buildinfo
VERSION     ?= dev
LDFLAGS     := -s -w -X $(BUILDINFO).Version=$(VERSION)

COMPOSE     := docker compose -f deployments/docker-compose.yml $(if $(wildcard .env),--env-file .env)
APP_COMPOSE := docker compose -f deployments/docker-compose.yml -f deployments/docker-compose.build.yml \
	$(if $(wildcard .env),--env-file .env) --profile app
# make up TAILSCALE=1 starts the container that is a device on the tailnet, too, and UPDATER=1 the
# updater, which only looks: images from a checkout have no release to go to.
TAILSCALE   ?=
UPDATER     ?=
# The commit that images built from this checkout report.
export ARK_COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null)

TEST_DB     := ark-test-db

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

## Run

.PHONY: db-up
db-up: ## Start Postgres on 127.0.0.1:5432
	$(COMPOSE) up -d --wait postgres

.PHONY: db-down
db-down: ## Stop Postgres (its data stays)
	$(COMPOSE) stop postgres

.PHONY: run
run: ## Run the API on :8080 with the settings of .env (after make db-up)
	@test -f .env || { echo "no .env: copy .env.example to .env and fill it in"; exit 1; }
	@set -a; . ./.env; set +a; \
	ARK_DATABASE_URL="$${ARK_DATABASE_URL:-postgres://ark:$${POSTGRES_PASSWORD:-change-me}@127.0.0.1:5432/ark?sslmode=disable}" \
	$(GO) run ./cmd/ark serve

.PHONY: web-dev
web-dev: ## Run the web app on :5173 with live reload (after make run)
	@set -a; [ ! -f .env ] || . ./.env; set +a; $(NPM) --prefix web run dev

.PHONY: up
up: ## Build the images from this checkout and run everything on :3000
	@test -f .env || { echo "no .env: copy .env.example to .env and fill it in"; exit 1; }
	$(APP_COMPOSE) $(if $(TAILSCALE),--profile tailscale) $(if $(UPDATER),--profile updater) up -d --build

.PHONY: down
down: ## Stop everything (data stays)
	$(APP_COMPOSE) --profile tailscale --profile updater down

.PHONY: example-plugin
example-plugin: ## Build the bundle of examples/plugins/http-json into dist
	examples/plugins/http-json/build.sh

## Generate

.PHONY: sqlc
sqlc: ## Generate the query code from the migrations and queries
	$(SQLC) generate

.PHONY: openapi
openapi: ## Write api/openapi.json from the routes
	$(GO) run ./cmd/ark openapi -out $(API_SPEC)

.PHONY: gen-api
gen-api: openapi ## Write the web app's API types from the routes
	$(NPM) --prefix web run gen:api

## Check

.PHONY: test
test: ## Go tests with the race detector, and the web app's
	$(GO) test -race ./...
	$(NPM) --prefix web test

.PHONY: test-db
test-db: ## The storage tests and the end-to-end test, against a throwaway Postgres
	@docker run -d --rm --name $(TEST_DB) -e POSTGRES_USER=ark -e POSTGRES_PASSWORD=ark -e POSTGRES_DB=ark \
		-p 127.0.0.1::5432 postgres:17-alpine >/dev/null
	@trap 'docker stop $(TEST_DB) >/dev/null' EXIT; \
	port="$$(docker port $(TEST_DB) 5432/tcp | sed 's/.*://')"; \
	ARK_TEST_DATABASE_URL="postgres://ark:ark@127.0.0.1:$$port/ark?sslmode=disable" \
	$(GO) test -race -count=1 ./internal/adapters/postgres/... ./cmd/ark/...

.PHONY: lint
lint: ## Lint Go and the web app
	$(GOLANGCI_LINT) run ./...
	$(NPM) --prefix web run lint

.PHONY: build
build: ## Build bin/ark, bin/ark-updater and the web app
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/ark ./cmd/ark
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/ark-updater ./cmd/ark-updater
	$(NPM) --prefix web run build

.PHONY: check
check: ## Everything CI checks, apart from the images and the database
	$(GO) test -race ./...
	$(GOLANGCI_LINT) run ./...
	$(SQLC) diff
	$(GO) mod tidy -diff
	@$(GO) run ./cmd/ark openapi -out - | diff -u $(API_SPEC) - || { echo "$(API_SPEC) is stale: run make gen-api"; exit 1; }
	$(NPM) --prefix web run check
	$(NPM) --prefix web run build
