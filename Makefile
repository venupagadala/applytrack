DB_URL ?= postgres://applytrack:applytrack@localhost:5432/applytrack?sslmode=disable

.PHONY: run run-mem test test-integration db-up up down vet

run-mem:            ## run with the in-memory store
	API_KEY=dev-key go run ./cmd/api

run: db-up          ## run against the local Postgres container
	API_KEY=dev-key DATABASE_URL="$(DB_URL)" go run ./cmd/api

test:
	go test -race ./...

test-integration: db-up
	TEST_DATABASE_URL="$(DB_URL)" go test -race -count=1 ./...

vet:
	go vet ./...

db-up:
	docker compose up -d --wait db

up:                 ## API + Postgres in containers
	docker compose up --build

down:
	docker compose down
