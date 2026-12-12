.PHONY: dev-backend dev-ui build ui-build vet test test-race test-cover test-integration test-ui test-all tidy up down

ui-build:
	cd web && npm install && npm run build && touch dist/.gitkeep

build: ui-build
	go build -trimpath -o bin/kuroko ./cmd/kuroko

dev-backend:
	go run ./cmd/kuroko

dev-ui:
	cd web && npm run dev

vet:
	go vet ./...

test:
	go test -v ./...

test-race:
	go test -race ./...

test-cover:
	go test -race -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -n 1

test-integration:
	@if [ -z "$(TEST_DATABASE_URL)" ]; then echo "Set TEST_DATABASE_URL (e.g. postgres://kuroko:kuroko@127.0.0.1:5432/kuroko_test?sslmode=disable)"; exit 1; fi
	go test -tags=integration -v ./internal/db

test-ui:
	cd web && npm test

test-all: vet test-race test-ui

tidy:
	go mod tidy

up:
	docker compose up --build -d

down:
	docker compose down
