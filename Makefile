.PHONY: setup subtitle-tools doctor media-fixture dev types check check-frontend check-backend test test-integration test-e2e build build-backend up down help

setup:
	node scripts/setup.mjs
	npm --prefix frontend ci
	go -C backend mod download
	go -C backend/internal/apitypes mod download

subtitle-tools:
	node scripts/setup.mjs --subtitle-tools

doctor:
	node scripts/native.mjs

media-fixture:
	node scripts/setup.mjs --media-fixture

dev:
	node scripts/dev.mjs

SUBTITLE_HELPER := $(abspath bin/subtitle-tools/bin/ffsubsync)
LAPSE_HELPER := $(abspath bin/subtitle-tools/bin/lapse)
MEDIA_VIDEO := $(abspath bin/test-media/real-helper-v1.mkv)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

TEST_HELPERS = $(if $(wildcard $(SUBTITLE_HELPER)),TEST_FFSUBSYNC_PATH="$(SUBTITLE_HELPER)") \
               $(if $(wildcard $(LAPSE_HELPER)),TEST_LAPSE_PATH="$(LAPSE_HELPER)") \
               $(if $(wildcard $(MEDIA_VIDEO)),TEST_MEDIA_VIDEO="$(MEDIA_VIDEO)")

APITYPES := go -C backend/internal/apitypes run .
GO_TAGS := nosqlite

types:
	$(APITYPES) > api/types.ts.tmp && mv api/types.ts.tmp api/types.ts

check: check-frontend check-backend

check-frontend:
	npm --prefix frontend run lint
	npm --prefix frontend run build
	node --test frontend/src/lib/*.test.ts

check-backend:
	$(APITYPES) | diff -u api/types.ts - || { echo 'api/types.ts is stale: run "make types" and commit it.'; exit 1; }
	go -C backend vet -tags $(GO_TAGS) ./...
	go -C backend/internal/apitypes vet ./...
	$(TEST_HELPERS) go -C backend test -tags $(GO_TAGS) -trimpath ./...

test:
	$(TEST_HELPERS) go -C backend test -tags $(GO_TAGS) -trimpath ./...

test-integration:
	node scripts/dev.mjs --test

test-e2e:
	./tests/e2e/run.sh

build:
	npm --prefix frontend run build
	find backend/internal/web/dist -mindepth 1 ! -name .gitkeep -delete
	cp -R frontend/dist/. backend/internal/web/dist/
	$(MAKE) build-backend

build-backend:
	mkdir -p bin
	CGO_ENABLED=1 go -C backend build -tags $(GO_TAGS) -trimpath -ldflags="-s -w -X github.com/IvanPopov200/Constellarr/backend/internal/operations.Version=$(VERSION)" -o ../bin/constellarr ./cmd/constellarr
	CGO_ENABLED=1 go -C backend build -tags $(GO_TAGS) -trimpath -ldflags="-s -w" -o ../bin/constellarr-migrate ./cmd/constellarr-migrate

up:
	docker compose up -d --build --wait

down:
	docker compose down

help:
	@echo "make setup             create .env, install frontend, Go, and subtitle dependencies"
	@echo "make subtitle-tools    install ffsubsync and LAPSE (Linux) into bin/subtitle-tools"
	@echo "make doctor            report missing or outdated native tools with install hints"
	@echo "make media-fixture     rebuild the synthetic video used by real-helper tests"
	@echo "make dev               run the API with SQLite and Vite"
	@echo "make types             regenerate api/types.ts from the backend's Go structs"
	@echo "make check             stale API types, lint, frontend build, Go vet and tests"
	@echo "make test              Go tests only"
	@echo "make test-integration  Go tests with isolated SQLite databases"
	@echo "make test-e2e          verify onboarding, downloads and restarts in Chromium with Docker"
	@echo "make build             build bin/constellarr"
	@echo "make up / make down    start or stop the Compose stack"
