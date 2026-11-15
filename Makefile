# ---------------------------------------------------------------------------
# overengineered-image-upload-api
# ---------------------------------------------------------------------------
SHELL         := /usr/bin/env bash
.SHELLFLAGS   := -euo pipefail -c
.DEFAULT_GOAL := help

SERVICES      := gateway catalog blobstore processor
MODULES       := gen pkg $(addprefix services/,$(SERVICES))
VERSION       ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
IMAGE_PREFIX  ?= imgapi
IMAGE_TAG     ?= dev

SQLC_VERSION  ?= 1.31.1
BUF_VERSION   ?= 1.75.0

UIDGID        := $(shell id -u):$(shell id -g)
DOCKER_RUN    := docker run --rm -u $(UIDGID) -e HOME=/tmp -v $(CURDIR):/src -w /src
SQLC          := $(DOCKER_RUN) sqlc/sqlc:$(SQLC_VERSION)
BUF           := $(DOCKER_RUN) bufbuild/buf:$(BUF_VERSION)
COMPOSE       := docker compose -f deploy/compose/compose.yaml

##@ Code generation
.PHONY: generate sqlc-gen sqlc-vet sqlc-diff proto-gen proto-lint proto-breaking

generate: proto-gen sqlc-gen ## Run every generator

sqlc-gen: ## Generate type-safe DB code from SQL (dockerised sqlc)
	$(SQLC) generate

sqlc-vet: ## Lint SQL queries with sqlc vet
	$(SQLC) vet

sqlc-diff: ## Fail if generated sqlc code is stale (CI)
	$(SQLC) diff

proto-gen: ## Generate protobuf + ConnectRPC code (dockerised buf)
	rm -rf gen/go
	$(BUF) generate

proto-lint: ## Lint protobuf definitions
	$(BUF) lint

proto-breaking: ## Detect breaking proto changes against main
	$(BUF) breaking --against '.git#branch=main'

##@ Development
.PHONY: tidy fmt vet lint test build

tidy: ## go mod tidy every module
	@for m in $(MODULES); do echo "tidy $$m"; (cd $$m && go mod tidy); done

fmt: ## gofmt everything
	gofmt -s -w $(MODULES)

vet: ## go vet every module
	@for m in $(MODULES); do (cd $$m && go vet ./...); done

lint: ## golangci-lint every module
	@for m in $(MODULES); do (cd $$m && golangci-lint run ./...); done

test: ## Unit tests (race detector on)
	@for m in $(MODULES); do (cd $$m && go test -race -count=1 ./...); done

build: ## Build all binaries into ./bin
	@mkdir -p bin
	@for s in $(SERVICES); do echo "build $$s"; go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/$$s ./services/$$s/cmd/$$s; done

##@ Containers
.PHONY: images up up-deps down logs

images: ## Build all service images
	@for s in $(SERVICES); do \
	  docker build -f deploy/docker/Dockerfile --build-arg SERVICE=$$s --build-arg VERSION=$(VERSION) \
	    -t $(IMAGE_PREFIX)/$$s:$(IMAGE_TAG) . ; \
	done

up: ## Run the full stack locally with docker compose
	$(COMPOSE) up -d --build

up-deps: ## Run only infrastructure (postgres, minio, nats, dozzle)
	$(COMPOSE) up -d postgres minio nats dozzle

down: ## Tear down compose stack (and volumes)
	$(COMPOSE) down -v

logs: ## Tail compose logs (or open Dozzle: http://localhost:8888)
	$(COMPOSE) logs -f

##@ Help
.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage: make \033[36m<target>\033[0m\n"} \
	  /^[a-zA-Z0-9_-]+:.*?##/ { printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2 } \
	  /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)
