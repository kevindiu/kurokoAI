.PHONY: dev build ui-build test tidy up down

ui-build:
	cd web && npm install && npm run build

build: ui-build
	go build -trimpath -o bin/kuroko ./cmd/kuroko

dev-backend:
	go run ./cmd/kuroko

dev-ui:
	cd web && npm run dev

test:
	go test -v ./...

tidy:
	go mod tidy

up:
	docker compose up --build -d

down:
	docker compose down
