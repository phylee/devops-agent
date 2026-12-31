.PHONY: version help install dev ui build package test test-ui test-go test-race lint check

help:
	@echo "make version    Show the client version and build number"
	@echo "make install    Install locked frontend dependencies"
	@echo "make dev        Start the macOS client with frontend hot reload"
	@echo "make build      Compile build/devops-agent for this Mac"
	@echo "make package    Package a universal macOS app and DMG"
	@echo "make test       Run frontend and Go tests"
	@echo "make test-ui    Run frontend tests"
	@echo "make test-go    Run Go tests"
	@echo "make test-race  Run Go tests with the race detector"
	@echo "make lint       Run TypeScript checks and go vet"
	@echo "make check      Check types, run tests with race detection and build"

version:
	@bash scripts/version.sh

install:
	cd frontend && bun install --frozen-lockfile

dev:
	./scripts/dev.sh

# The desktop package embeds frontend/dist even when running go test or go vet.
ui:
	cd frontend && bun run build

build: SHELL := /bin/bash
build: ui
	mkdir -p build
	@. ./scripts/version.sh && \
	CGO_ENABLED=1 CGO_LDFLAGS="$(CGO_LDFLAGS) -framework UniformTypeIdentifiers" \
		go build -ldflags "$$version_ldflags" -trimpath -tags desktop,production -o build/devops-agent .

package:
	./scripts/package-mac.sh

test: test-ui test-go

test-ui:
	cd frontend && bun run test

test-go: ui
	go test ./...

test-race: ui
	go test -race ./...

lint: ui
	cd frontend && bun run typecheck
	go vet ./...

check: lint test-ui test-race build
