.PHONY: check-pre-commit compose-down compose-up dev workspace audit build build-web cover cover-html docker-build docker-run fmt lint run test tidy update-deps web-dev web-install

.DEFAULT: help
help:
	@echo "make dev"
	@echo "	setup development environment (Git hooks)"
	@echo "make workspace"
	@echo "	create a local go.work for zerohttp, config, and contrib"
	@echo "make audit"
	@echo "	conduct quality checks"
	@echo "make build"
	@echo "	typecheck and build the SPA, then the Go binary"
	@echo "make build-web"
	@echo "	typecheck and build the SPA into web/dist"
	@echo "make cover"
	@echo "	generate coverage report"
	@echo "make cover-html"
	@echo "	generate coverage HTML report"
	@echo "make compose-up"
	@echo "	run the app and Redis with docker compose"
	@echo "make compose-down"
	@echo "	stop the compose stack"
	@echo "make docker-build"
	@echo "	build docker image"
	@echo "make docker-run"
	@echo "	run docker image in demo mode"
	@echo "make fmt"
	@echo "	fix code format issues"
	@echo "make lint"
	@echo "	run lint checks"
	@echo "make run"
	@echo "	run the Go server (builds the SPA first if needed)"
	@echo "make test"
	@echo "	run all tests"
	@echo "make tidy"
	@echo "	clean and tidy dependencies"
	@echo "make update-deps"
	@echo "	update dependencies"
	@echo "make web-install"
	@echo "	install SPA dependencies"
	@echo "make web-dev"
	@echo "	run the Vite dev server (proxies /api to the Go server)"

# Explicit paths keep the Go tooling out of web/node_modules. Some JS packages
# ship Go files of their own, and ./... would compile them.
GO_PKGS := ./cmd/... ./internal/... ./web
GOTESTSUM := go run gotest.tools/gotestsum@v1.13.0 -f testname -- $(GO_PKGS) -race -count=1
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@v1.11.0
GOFUMPT := go run mvdan.cc/gofumpt@v0.12.0 -w
TESTFLAGS := -shuffle=on
COVERFLAGS := -covermode=atomic
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

# gofumpt takes files or directories. web only has embed.go at the top level;
# excluding web/node_modules is what matters.
FMT_PATHS := ./cmd ./internal ./web/embed.go

check-pre-commit:
ifeq (, $(shell which pre-commit))
	$(error "pre-commit not in $(PATH), pre-commit (https://pre-commit.com) is required")
endif

# Local checkouts used to build against the unreleased v2 modules.
ZEROHTTP_DIR ?= ../zerohttp
CONFIG_DIR ?= ../zerohttp-config
CONTRIB_DIR ?= ../zerohttp-contrib

# Temporary scaffolding for unreleased v2 modules. Remove the workspace
# target and local checkouts once the modules resolve from the module proxy.
workspace:
	rm -f go.work go.work.sum
	go work init
	go work edit -go=1.27.0
	go work use .
	@if [ -f "$(ZEROHTTP_DIR)/go.mod" ]; then \
		go work use "$(ZEROHTTP_DIR)"; \
		go work edit -replace=go.zerohttp.dev/zerohttp/v2@v2.0.0="$(ZEROHTTP_DIR)"; \
	fi
	@if [ -f "$(CONFIG_DIR)/go.mod" ]; then \
		go work use "$(CONFIG_DIR)"; \
		go work edit -replace=go.zerohttp.dev/config/v2@v2.0.0="$(CONFIG_DIR)"; \
	fi
	@if [ -f "$(CONTRIB_DIR)/middleware/ratelimit/redis/go.mod" ]; then \
		go work use "$(CONTRIB_DIR)/middleware/ratelimit/redis"; \
		go work edit -replace=go.zerohttp.dev/contrib/middleware/ratelimit/redis/v2@v2.0.0="$(CONTRIB_DIR)/middleware/ratelimit/redis"; \
	fi
	@if [ -f "$(CONTRIB_DIR)/middleware/tracer/otel/go.mod" ]; then \
		go work use "$(CONTRIB_DIR)/middleware/tracer/otel"; \
		go work edit -replace=go.zerohttp.dev/contrib/middleware/tracer/otel/v2@v2.0.0="$(CONTRIB_DIR)/middleware/tracer/otel"; \
	fi

dev: check-pre-commit workspace
	pre-commit install

audit: workspace
	go mod verify
	$(GOVULNCHECK) $(GO_PKGS)

web-install:
	cd web && npm ci

build-web:
	cd web && npm run build

web-dev:
	cd web && npm run dev

# The Go build embeds web/dist, so build the SPA first.
build: build-web workspace
	go build -o bin/server ./cmd/api

cover: workspace
	$(GOTESTSUM) $(TESTFLAGS) $(COVERFLAGS)

cover-html: workspace
	$(GOTESTSUM) $(TESTFLAGS) $(COVERFLAGS) -coverprofile=coverage.out
	go tool cover -html=coverage.out

fmt:
	$(GOFUMPT) $(FMT_PATHS)
	cd web && npm run lint:fix

lint: workspace
	$(GOLANGCI_LINT) run $(GO_PKGS)
	cd web && npm run lint

run: build-web workspace
	go run ./cmd/api

test: workspace
	$(GOTESTSUM) $(TESTFLAGS)
	cd web && npm run test -- --run

tidy:
	go mod tidy -v

update-deps: tidy
	go get -u $(GO_PKGS)
	cd web && npm update

docker-build:
	docker build -t zerohttp-example-fullstack .

# The image refuses to start without FULLSTACK_AUTH_JWT_SECRET/FULLSTACK_AUTH_CSRF_KEY unless FULLSTACK_SERVER_DEV_MODE=true.
# This target runs the demo with the development defaults.
docker-run:
	docker run --name zerohttp-example-fullstack -p 8080:8080 --rm -e FULLSTACK_SERVER_DEV_MODE=true zerohttp-example-fullstack

# Demo stack with Redis-backed revocation and rate limiting.
compose-up:
	docker compose up --build

compose-down:
	docker compose down
