# .env (git-ignored) holds DATABASE_URL, API_KEY, PORT. Values must be unquoted.
-include .env
export

LOCAL_DB_URL := postgres://applytrack:applytrack@localhost:5432/applytrack?sslmode=disable

.PHONY: install-mcp run run-local run-mem test test-integration db-up up down vet

run:                ## run with settings from .env (Neon)
	go run ./cmd/api

run-local: db-up    ## run against the local Postgres container
	API_KEY=dev-key DATABASE_URL="$(LOCAL_DB_URL)" go run ./cmd/api

run-mem:            ## run with the in-memory store
	API_KEY=dev-key DATABASE_URL= go run ./cmd/api

test:
	go test -race ./...

test-integration: db-up
	TEST_DATABASE_URL="$(LOCAL_DB_URL)" go test -race -count=1 ./...

vet:
	go vet ./...

db-up:
	docker compose up -d --wait db

up:                 ## API + Postgres in containers
	docker compose up --build

down:
	docker compose down

install-mcp:        ## build the MCP server into $(go env GOPATH)/bin
	go install ./cmd/applytrack-mcp
