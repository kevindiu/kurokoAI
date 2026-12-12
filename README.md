# kurokoAI

A personal, self-hosted AI Harness built in **Go** + **PostgreSQL 18 (`pgvector`)** + **React 19** where anyone can just start chatting—with zero manual setup—and the system automatically organizes conversations into **Topic Spaces** and builds, verifies, hosts, and evolves dedicated **Go Web Apps** exposed seamlessly at `/apps/<topic-slug>/` inside the same Harness container.

## Key Features

- **Omni-Chat & Auto-Topic Clustering**: Just start typing. `kurokoAI` uses PostgreSQL `pgvector` + a fast classifier LLM to automatically attach messages to existing Topic Spaces or create new ones.
- **On-Demand Go Web Apps at `/apps/<slug>/`**:
  - Runs as compiled Go subprocesses over Unix Domain Sockets inside the **same Harness container** (no separate backend containers, no Docker-in-Docker, no Node.js at runtime).
  - Powered by **`pkg/appkit`** + **Datastar v1** (bundled offline at `/assets/datastar.js`) + **PostgreSQL 18**.
  - **Scale-to-Zero**: Idle Topic Apps sleep automatically to 0 MB RAM and cold-start in ~20ms on the next request.
  - **Deterministic QA Sensors**: Static Go AST security scan (blocks `os/exec`, `syscall`, `unsafe`, `plugin`), `go vet`, offline `go build` (`GOPROXY=off`), and live HTTP smoke-test auto-healing loop before exposing any URL.
  - **1-Click Rollback & Runtime Self-Healing**: Atomic versioned releases with instant rollback and automatic AI panic-fix button.
  - **Path-Scoped CSP**: Reverse proxy restricts each `/apps/<slug>/` app's `connect-src` and `form-action` strictly to its own sub-path.
- **Isolated Per-Topic PostgreSQL 18 Databases**: Each Topic App automatically gets its own least-privilege PostgreSQL role and isolated database where it can freely create custom schemas, relational tables, `JSONB`, full-text search, `pgvector` columns, and `LISTEN`/`NOTIFY` live sync channels—completely isolated from the main Harness DB.
- **All Mainstream LLM Providers**: Native official Go SDKs for **OpenAI**, **Anthropic (Claude)**, **Google Gemini**, plus **OpenRouter**, **Ollama**, and any **OpenAI-compatible** endpoint—configurable live in the Settings UI with role-based routing (`Chat`, `Fast Router`, `App Builder`, `Embeddings`).
- **Official MCP Go SDK**: Connect `stdio` or `HTTP` MCP servers live from the Settings UI.

## Quick Start (Docker Compose — Recommended)

```bash
cp .env.example .env
# (Optional) Add your LLM API keys in .env, or configure them directly in the web Settings UI!
docker compose up --build
```

Open **http://localhost:8080** in your browser. Click **Settings & AI Providers** in the bottom-left sidebar to add your OpenAI / Anthropic / Gemini / OpenRouter / Ollama key and start chatting!

## Local Development (Without Docker for Go)

1. Start PostgreSQL 18 with `pgvector`:
   ```bash
   docker run -d --name kuroko-pg -e POSTGRES_USER=kuroko -e POSTGRES_PASSWORD=kuroko -e POSTGRES_DB=kuroko -p 5432:5432 --shm-size=1g pgvector/pgvector:pg18
   ```
2. Build & run `kurokoAI`:
   ```bash
   make build
   DATABASE_URL="postgres://kuroko:kuroko@localhost:5432/kuroko?sslmode=disable" ./bin/kuroko
   ```

See [docs/DESIGN.md](docs/DESIGN.md) for the complete architecture and design specification.
