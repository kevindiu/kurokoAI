# Stage 1: Build React 19 + Tailwind CSS v4 + shadcn/ui Main Shell
FROM node:22-slim AS ui-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm install
COPY web/ ./
RUN npm run build

# Stage 2: Single-Container kurokoAI Harness (Go binary + embedded UI + pre-warmed offline Go build cache)
FROM golang:1.25-bookworm

# Install git (embedded per-topic repos), postgresql-client (pg_dump/psql snapshots), and ca-certificates
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    git \
    postgresql-client \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=ui-builder /src/web/dist ./web/dist

# Build main kurokoAI harness binary AND pre-warm Go build cache for pkg/appkit + pgx/v5 so generated Go Topic Apps compile offline in <1s
RUN go build -trimpath -o /usr/local/bin/kuroko ./cmd/kuroko && \
    go build ./pkg/appkit/...

ENV PORT=8080 \
    DATA_DIR=/data \
    SOCKET_DIR=/tmp/kuroko/apps \
    KUROKO_REPO_ROOT=/app \
    KUROKO_OFFLINE_BUILD=true

VOLUME ["/data"]
EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/kuroko"]
