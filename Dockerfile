# Stage 1: Build React 19 + Tailwind CSS v4 + shadcn/ui Main Shell (runs natively on BUILDPLATFORM)
FROM --platform=$BUILDPLATFORM node:24-slim AS ui-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN if [ -f package-lock.json ]; then npm ci; else npm install; fi
COPY web/ ./
RUN npm run build

# Stage 2: Single-Container kurokoAI Personal AI PaaS
# Includes compiled Go binary, embedded UI, git, pg_dump/psql, and pre-warmed offline Go build cache
FROM golang:1.27-bookworm

ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown

LABEL org.opencontainers.image.title="kurokoAI" \
      org.opencontainers.image.description="Self-hosted Personal AI PaaS with auto-routed Topic Spaces, isolated PostgreSQL 18 DBs, and on-demand Go + Datastar Web Apps" \
      org.opencontainers.image.source="https://github.com/kevindiu/kurokoAI" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}"

# Install git (embedded per-topic repos), postgresql-client (pg_dump/psql snapshots), curl (healthcheck), and ca-certificates
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    git \
    postgresql-client \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=ui-builder /src/web/dist ./web/dist

# Build main kurokoAI harness binary with version ldflags AND pre-warm Go build cache for pkg/appkit
# so generated Go Topic Apps compile offline in ~1-2s inside the same container.
RUN go build -trimpath \
    -ldflags="-s -w -X github.com/kevindiu/kurokoAI/internal/config.Version=${VERSION} -X github.com/kevindiu/kurokoAI/internal/config.Commit=${COMMIT} -X github.com/kevindiu/kurokoAI/internal/config.BuildDate=${BUILD_DATE}" \
    -o /usr/local/bin/kuroko ./cmd/kuroko && \
    go build ./pkg/appkit/...

ENV PORT=8080 \
    DATA_DIR=/data \
    SOCKET_DIR=/tmp/kuroko/apps \
    KUROKO_REPO_ROOT=/app \
    KUROKO_OFFLINE_BUILD=true

VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD curl -fsS "http://127.0.0.1:${PORT}/api/health" || exit 1

ENTRYPOINT ["/usr/local/bin/kuroko"]
