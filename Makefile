.PHONY: help db api web test test-api test-web lint build seed

help:
	@echo "make db        start Postgres (docker compose)"
	@echo "make api       run the Go API on :8080 (migrates on start)"
	@echo "make web       install JS deps"
	@echo "make test      run all tests (Go uses an embedded Postgres, no Docker needed)"
	@echo "make build     build the API and all web apps"

db:
	docker compose up -d postgres redis mailpit

# No Docker? run an embedded Postgres on :5432 instead (data in ~/.cache/restaurant-os-pg)
db-embedded:
	cd apps/api && go run ./cmd/devdb

api:
	cd apps/api && AUTO_APPROVE_MERCHANTS=true go run ./cmd/server

web:
	pnpm install

test: test-api test-web

test-api:
	cd apps/api && go vet ./... && go test -race -count=1 ./...

test-web:
	pnpm -r typecheck && pnpm -r test

build:
	cd apps/api && go build -o bin/server ./cmd/server
	pnpm -r build

fmt:
	cd apps/api && gofmt -l -w .
