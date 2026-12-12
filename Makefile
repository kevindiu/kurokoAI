.PHONY: dev-backend dev-ui build ui-build vet test test-race test-cover test-integration test-ui test-all docker-build release tidy up down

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

docker-build:
	docker build --build-arg VERSION=local --build-arg COMMIT=$$(git rev-parse --short HEAD) -t kurokoai:local .

# Tag and push a SemVer release to trigger automatic multi-arch GHCR Docker build + GitHub Release:
#   make release V=v0.1.0
release:
	@if [ -z "$(V)" ]; then echo "Usage: make release V=v0.1.0"; exit 1; fi
	@case "$(V)" in v*.*.*) ;; *) echo "Version must start with v and follow SemVer (e.g. v0.1.0)"; exit 1 ;; esac
	@if [ -n "$$(git status --porcelain)" ]; then echo "Working tree is dirty — commit or stash changes first"; exit 1; fi
	git tag -a "$(V)" -m "Release $(V)"
	git push origin "$(V)"
	@echo "Pushed tag $(V) — GitHub Actions is now building & pushing ghcr.io/kevindiu/kurokoai:$(V)!"

tidy:
	go mod tidy

up:
	docker compose up --build -d

down:
	docker compose down
