.DEFAULT_GOAL := help

GO ?= go
BINARY ?= bin/tgaia
TEST_ARGS ?=

.PHONY: help build test test-race test-webui vet check

help:
	@printf '%s\n' \
	  'make build      Build the binary (default: bin/tgaia, CGO disabled)' \
	  'make test       Run all Go tests (CGO disabled)' \
	  'make test-webui Run legacy pure-model UI tests' \
	  'make test-react Run React integration tests (npm ci --prefix web first)' \
	  'make build-webui Build embedded React assets (Node.js 24+)'  \
	  'make test-race  Run all tests with the race detector (requires C compiler)' \
	  'make vet        Run go vet' \
	  'make check      Run tests and go vet' \
	  'Overrides: GO, BINARY, TEST_ARGS; standard Go environment variables are respected.'

build: build-webui
	@mkdir -p "$(dir $(BINARY))"
	CGO_ENABLED=0 $(GO) build -trimpath -o "$(BINARY)" ./cmd/tgaia

test:
	CGO_ENABLED=0 $(GO) test $(TEST_ARGS) ./...

test-race:
	CGO_ENABLED=1 $(GO) test -race $(TEST_ARGS) ./...

vet:
	CGO_ENABLED=0 $(GO) vet ./...

check: test vet

test-webui:
	node --test internal/webui/tests/*.test.cjs

.PHONY: build-webui test-react
build-webui:
	npm ci --prefix web
	npm run build --prefix web

test-react:
	npm test --prefix web
