# kurokoAI — Personal AI PaaS

> **Your own self-hosted Personal AI PaaS (個人微型雲端平台).** Just start chatting in plain language—`kurokoAI` automatically organizes your conversations into **Topic Spaces**, provisions isolated **PostgreSQL 18** databases, and builds, verifies, deploys, monitors, schedules, and evolves live **Go Web Apps** under `/apps/<topic-slug>/`, all inside a single Harness container.

## Why a Personal AI PaaS?

Think of **Heroku / Vercel / Cloudflare Workers**, except **an AI Agent Harness builds and maintains the apps for you**, and **the interface is simple enough for anyone to use**—with full engineering superpowers tucked cleanly behind **Developer Mode**.

### Core Platform Capabilities

- **Auto-Organized Topic Spaces**: Omni-Chat entry with `pgvector` semantic routing, mid-conversation **Topic Drift Detection** + 1-click Split, plus Pin, Rename, Merge, and Archive.
- **Single-Container Go Micro-Apps at `/apps/{slug}/`**:
  - Runs as isolated Go child processes over Unix Domain Sockets with **~20ms Scale-to-Zero** (0 MB RAM when idle, zero Docker-in-Docker, zero Node.js at runtime).
  - Built on **`pkg/appkit`** + **Datastar v1.0.5** + **AppKit CSS** + offline **Chart.js v4**.
  - **Deterministic CI/CD Sensors**: Go AST security scan (blocks `os/exec`, `syscall`, `unsafe`, `plugin`) → `go vet` → offline `GOPROXY=off` `go build` → live Unix-socket HTTP smoke test → up to 4 auto-healing retries → atomic version swap.
- **Per-Topic PostgreSQL 18 Isolation**: Every Topic App receives its own least-privilege Postgres role and isolated database (`kuroko_app_<id>`) for custom schemas, relational SQL, `JSONB`, full-text search, `pgvector`, and `LISTEN/NOTIFY` zero-refresh sync—plus **SQL Playground** and 1-click **CSV / JSON / SQL** export.
- **Embedded Per-Topic Git & Instant Rollback**: Automatic branch-verified Git commits & version tags (`v1`, `v2`, ...) per topic, Visual Red/Green Diff viewer, `.zip` Git repo export, and 1-click Rollback (**Code Only** or **+ DB Snapshot**).
- **Per-Topic Cron Jobs & Inbound Webhooks**:
  - Built-in Cron scheduler (`robfig/cron/v3`) with a universal `Schedules` page (Run Now, Run History, AI `manage_topic_cron` tool, and automatic alerts).
  - Inbound Webhooks (`POST /hooks/{slug}/{token}`) to trigger Topic Apps or AI Agents from iOS Shortcuts, Home Assistant, GitHub, or Zapier.
- **Proactive Outbound Notifications**: Telegram Bot, Discord, Slack, ntfy.sh, and Generic Webhooks—callable from Cron Jobs, the AI (`send_notification`), and generated Go Apps (`app.Notify()`).
- **Platform SDK Superpowers**: Generated apps can call `app.AskAI()` (controlled, rate-limited AI RPC without holding API keys), `app.Notify()`, and `app.Secret()` (per-topic AES-GCM encrypted Secrets Vault).
- **Production Guardrails & Observability**:
  - Live SSE log tailing, PID/RSS/`GOMEMLIMIT=128MiB` telemetry, Restart/Sleep controls.
  - **Crash-Loop Circuit Breaker** (3 crashes in 60s pauses app, logs audit event, pushes alert, and offers 1-click AI auto-fix).
  - **Path-Scoped CSP** on `/apps/{slug}/`, AES-GCM encryption at rest, per-app rate limits, **Security Audit Log**, and **30-Day LLM Token/Cost Ledger**.
- **All Mainstream LLMs + Multimodal + Official MCP Go SDK**: OpenAI, Anthropic (Claude), Google Gemini, OpenRouter, Ollama, and custom OpenAI-compatible endpoints (including Vision images & PDFs), plus `stdio`/`HTTP` MCP servers with Deferred Tool Loading and HITL approvals.

## Quick Start (Docker Compose)

```bash
cp .env.example .env
# Optional: set LLM API keys or KUROKO_PASSWORD in .env, or configure everything live in the Settings UI
docker compose up --build
```

Open **http://localhost:8080** → click **Settings & AI Providers** to add your OpenAI / Anthropic / Gemini / OpenRouter / Ollama key and start building!

## Local Development

1. Start PostgreSQL 18 with `pgvector`:
   ```bash
   docker run -d --name kuroko-pg -e POSTGRES_USER=kuroko -e POSTGRES_PASSWORD=kuroko -e POSTGRES_DB=kuroko -p 5432:5432 --shm-size=1g pgvector/pgvector:pg18
   ```
2. Build & run `kurokoAI`:
   ```bash
   make build
   DATABASE_URL="postgres://kuroko:kuroko@localhost:5432/kuroko?sslmode=disable" ./bin/kuroko
   ```

See [docs/DESIGN.md](docs/DESIGN.md) for the complete Personal AI PaaS architecture, security model, and roadmap.
