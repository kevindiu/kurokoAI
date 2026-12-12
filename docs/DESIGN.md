# kurokoAI — Personal AI PaaS Architecture & Design Document

> **Vision**: **kurokoAI is a Personal AI PaaS (個人微型雲端平台)** — a self-hosted, single-container micro-cloud where anyone can simply start chatting in plain language, and the platform automatically organizes conversations into **Topic Spaces**, provisions isolated **PostgreSQL 18** databases, and builds, verifies, deploys, monitors, schedules, and evolves live **Go Web Apps** exposed cleanly under `https://<domain>/apps/<topic-slug>/`.
>
> Like **Heroku / Vercel / Cloudflare Workers**, except **the developer is an AI Agent Harness** and **the interface is simple enough for anyone to use**.

---

## 1. Core Concept: What Is a "Personal AI PaaS"?

Traditional AI chat tools stop at text walls. Traditional PaaS platforms (Vercel, Railway, Fly.io) require engineers to write code, manage repos, wire databases, configure secrets, set up cron jobs, and deploy containers.

**kurokoAI merges both worlds into one self-hosted personal micro-cloud:**

| Traditional PaaS Primitive | How `kurokoAI` Delivers It Automatically |
|---|---|
| **Projects / Workspaces** | **Auto-Organized Topic Spaces** (Omni-Chat + `pgvector` semantic routing + Topic Drift split) |
| **App Hosting & Routing** | **Compiled Go Micro-Apps** running as isolated child processes inside the Harness container, served at `/apps/{slug}/` via Unix Domain Sockets with **~20ms Scale-to-Zero** |
| **Managed Database** | **Per-Topic PostgreSQL 18 Databases** with dedicated least-privilege roles (`kuroko_app_<id>`), custom schemas, `JSONB`, FTS, `pgvector`, and `LISTEN/NOTIFY` |
| **CI/CD & Source Control** | **Embedded Per-Topic Git Repo** + deterministic QA pipeline (**Go AST Security Scan -> `go vet` -> Offline `GOPROXY=off` `go build` -> HTTP Smoke Test -> Fast-Forward Merge & `vN` Tag -> Atomic Swap & 1-Click Rollback w/ DB Snapshot**) |
| **Cron & Automations** | **Per-Topic Cron Scheduler** (`agent_prompt` or `app_webhook`) + universal `Schedules` UI + `manage_topic_cron` AI tool |
| **Secrets & Triggers** | **AES-GCM Secrets Vault** (`SECRET_<KEY>` per app) + **Inbound Webhooks** (`POST /hooks/{slug}/{token}`) |
| **Platform SDK (`pkg/appkit`)** | Unified Go runtime giving every generated app Unix sockets, `pgxpool`, Datastar v1 SSE, offline Chart.js, `app.AskAI()` RPC, `app.Notify()` alerts, `app.Secret()`, and panic self-healing |
| **Observability & Guardrails** | **Live SSE Log Tail**, RSS/Uptime/`GOMEMLIMIT=128MiB`, **Crash-Loop Circuit Breaker**, Per-App Rate Limiter, **Security Audit Trail**, and **LLM Token/Cost Ledger** |
| **Everyday UX** | **Progressive Disclosure**: Non-technical users see Omni-Chat, Visual Topic Cards, Live App Preview, Schedules, and 1-Click Data Export; engineers unlock Developer Mode (Git Diff, SQL Playground, Live Logs, Secrets, Webhooks, Tool Traces, Audit Log) |

---

## 2. High-Level Personal AI PaaS Architecture

```mermaid
flowchart TD
    User["User (Web / Mobile PWA)"] -->|"HTTPS :8080"| Router["Main Go HTTP Server & Control Plane"]
    External["iOS Shortcuts / GitHub / Home Assistant"] -->|"POST /hooks/{slug}/{token}"| Router

    subgraph HarnessContainer["kurokoAI Personal AI PaaS (Single Harness Container)"]
        Router -->|"/"| ShellUI["Embedded React 19 + Tailwind v4 + shadcn/ui Shell"]
        Router -->|"/assets/*"| StaticAssets["Offline Datastar v1 + AppKit CSS + Chart.js v4"]
        Router -->|"/api/ag-ui/*"| AGUI["AG-UI SSE Stream + HITL Approval Broker"]
        Router -->|"/api/*"| PlatformAPI["Topics, Cron, Git, Logs, SQL, Secrets, Webhooks, Usage, Audit"]
        Router -->|"/internal/*"| InternalRPC["Rate-Limited App RPCs (/internal/ai, /internal/notify, /internal/app-event)"]
        Router -->|"/apps/{slug}/*"| AppProxy["Scale-to-Zero Reverse Proxy (StripPrefix + Path-Scoped CSP)"]

        AGUI --> Orchestrator["Agent Harness Orchestrator"]
        Scheduler["Per-Topic Cron Scheduler (robfig/cron v3)"] --> Orchestrator
        Scheduler --> ProcMgr

        Orchestrator --> TopicRouter["Auto-Topic Router & Drift Detector"]
        Orchestrator --> ContextMgr["Context Budgeter (Active Compaction + Offloading)"]
        Orchestrator --> LLMHub["Multi-Provider LLM Router + Token/Cost Ledger"]
        Orchestrator --> MCPMgr["Official MCP Go Client (Deferred Tool Loading + HITL)"]
        Orchestrator --> AppBuilder["App Builder Sub-Agent + QA Sensors"]

        AppBuilder --> DBProv["PostgreSQL DB & Role Provisioner"]
        AppBuilder --> GitRepo["Per-Topic Embedded Git Engine"]
        AppBuilder -->|"AST -> vet -> offline build -> smoke test"| AppFS["/data/apps/{slug}/releases/vN"]
        AppBuilder -->|"Atomic Swap & Reload"| ProcMgr["Subprocess Manager (Unix Sockets + GOMEMLIMIT + Circuit Breaker)"]
        AppProxy -->|"Unix Socket HTTP"| ProcMgr

        ProcMgr --> App1["Go Subprocess: /apps/tokyo-trip/ (128MiB cap)"]
        ProcMgr --> App2["Go Subprocess: /apps/budget/ (Sleeping 0 MB)"]
        App1 -.->|"app.AskAI / app.Notify / EmitStateChange"| InternalRPC
        Notifier["Outbound Notification Hub (Telegram / Discord / Slack / ntfy / Webhook)"]
        InternalRPC --> Notifier
        Scheduler --> Notifier
        ProcMgr -.->|"Crash-Loop Alert"| Notifier
    end

    subgraph PostgresService["PostgreSQL 18 + pgvector"]
        MainDB["DB: kuroko (Control Plane, pgvector, AES-GCM Secrets, Cron, Usage, Audit)"]
        TopicDB1["DB: kuroko_app_tokyo (Isolated Role, Custom Schemas/JSONB/FTS/Vector/NOTIFY)"]
        TopicDB2["DB: kuroko_app_budget (Isolated Role, Custom Schemas/JSONB/FTS/Vector/NOTIFY)"]
    end

    Orchestrator --> MainDB
    DBProv -->|"CREATE ROLE / CREATE DATABASE"| PostgresService
    App1 -->|"Least-Privilege Role"| TopicDB1
    App2 -->|"Least-Privilege Role"| TopicDB2
    Orchestrator -.->|"Read-Only Introspection & SQL Playground"| TopicDB1
    LLMHub --> Providers["OpenAI / Anthropic / Gemini / OpenRouter / Ollama / Custom"]
```

---

## 3. Technology Stack (2026)

| Layer | Technology / Library | Role in Personal AI PaaS |
|---|---|---|
| **Core Runtime** | **Go 1.25+ / 1.27** (`net/http`, `httputil.ReverseProxy`, `go/ast`) | Single-binary Control Plane + sub-second offline compilation of generated Go micro-apps |
| **Database & Vectors** | **PostgreSQL 18 (`pgvector/pgvector:pg18`)** + **`pgx/v5`** + **`pgvector-go`** | Multi-model data engine: relational SQL, `JSONB`, FTS, `pgvector`, `LISTEN/NOTIFY`, and engine-level per-topic DB/Role isolation |
| **LLM Providers** | Official `openai-go/v3`, `anthropic-sdk-go`, `google.golang.org/genai` | Native streaming, tool calling, multimodal Vision/PDF, embeddings, role-based routing, and token/cost telemetry |
| **MCP Extensibility** | Official **`github.com/modelcontextprotocol/go-sdk`** | `stdio` and `HTTP` MCP clients with Deferred Tool Loading (`search_mcp_tools`) and HITL approval gates |
| **Scheduling & VCS** | **`robfig/cron/v3`** + **Embedded Git (`internal/gitrepo`)** | Per-topic scheduled automations and branch-verified commit/tag/diff/archive source control |
| **Main Shell UI** | **React 19 + TypeScript + Vite + Tailwind CSS v4 + shadcn/ui** | Embedded via `//go:embed` (zero Node.js at runtime); mobile-responsive Split-View + Developer Mode |
| **Generated Topic Apps** | **Pure Go + `pkg/appkit` + Datastar v1.0.5 + AppKit CSS + Chart.js v4** | Offline-bundled hypermedia + reactive signals + SSE DOM morphing + interactive charts |

---

## 4. Implemented Platform Subsystems (Current State)

1. **Auto-Topic Spaces & Lifecycle**:
   - Omni-Inbox semantic routing (`pgvector` + Fast LLM), mid-conversation **Topic Drift Detection** + 1-click **Split**, plus **Rename / Pin / Merge / Archive / Delete**.
2. **Per-Topic PostgreSQL 18 Isolation & SQL Tools**:
   - Automatic least-privilege Role + Database provisioning (`kuroko_app_<id>`), `REVOKE PUBLIC` cross-DB isolation, `InspectTopicDB`, read-only agent `query_topic_db`, Developer **SQL Playground**, and 1-click **CSV / JSON / SQL Dump** export.
3. **Single-Container Go Micro-App Engine (`/apps/{slug}/`)**:
   - `pkg/appkit` SDK (Unix sockets, `pgxpool`, Datastar v1 SSE, offline Chart.js, `app.AskAI()`, `app.Notify()`, `app.Secret()`, `ListenNotify` zero-refresh sync, panic self-healing UI).
   - **QA Sensors Pipeline**: Go AST import scanner -> `go vet` -> offline `GOPROXY=off` `go build` -> live temp-socket HTTP smoke test -> up to 4 auto-healing retries -> Git branch merge & tag `vN` -> atomic release swap.
   - **Rollback**: Instant switch to any prior release (`Code Only` or `+ DB Backup` via pre-upgrade `pg_dump` snapshot).
4. **Automations, Integrations & Notifications**:
   - **Per-Topic Cron Jobs** (`agent_prompt` / `app_webhook`, Run Now, Run History, `manage_topic_cron` AI tool, `notify_on` alert policy).
   - **Inbound Webhooks** (`POST /hooks/{slug}/{token}` for iOS Shortcuts, GitHub, Home Assistant, Zapier).
   - **Outbound Notification Hub** (Telegram Bot, Discord, Slack, ntfy.sh, Generic Webhook).
   - **Multimodal Vision & PDF** support across OpenAI, Anthropic, and Gemini.
5. **Security & Production Guardrails**:
   - **AES-GCM Encryption at Rest** for LLM API keys, Topic Secrets Vault, and Notification Channel credentials.
   - **Path-Scoped CSP** on `/apps/{slug}/` and `/apps/{slug}~preview/` (`connect-src` & `form-action` restricted strictly to that app's sub-path) + `X-Kuroko-Client: shell` API guard + optional `KUROKO_PASSWORD` login + per-app shareable links.
   - **`GOMEMLIMIT=128MiB`** per subprocess + **Per-App Sliding Rate Limiter** (`/internal/ai`, `/internal/notify`, `/internal/event`) + **Crash-Loop Circuit Breaker** (3 crashes/60s pauses app, logs audit event, sends alert) + **Security Audit Trail** (`audit_logs`) + **30-Day LLM Token/Cost Ledger**.
6. **PaaS Control Plane, Object Storage, Preview Deployments & Cross-Topic Event Bus**:
   - **Fleet Dashboard (`/api/fleet`)**: Live overview of all Topic Apps, RAM, PostgreSQL DB sizes (`pg_database_size`), Blobs, Cron/Webhooks, 30-day spend, plus 1-click **Sleep All**.
   - **Per-Topic Blob Storage (`pkg/appkit`)**: Isolated `/data/apps/{slug}/blobs/` with `PutBlob`/`GetBlob`/`ListBlobs`/`DeleteBlob`/`BlobURL` and auto-registered `/_blobs/{id}` route + Blobs browser UI.
   - **Staging Preview (`/apps/{slug}~preview/`) & Inline Go Code IDE**: Edit `main.go` directly in Developer Mode, run full AST/vet/build/smoke-test QA, deploy to owner-only Preview, and click **Promote to Production** or **Discard**.
   - **Cross-Topic Event Bus & `@topic` Mentions**: Pub/Sub subscriptions (`topic_subscriptions`, `topic_events`, `app.PublishEvent`) linking topics together, plus read-only `@slug` cross-topic references in Chat.

---

## 5. Personal AI PaaS Roadmap (Next Evolution)

1. **App Blueprints & 1-Click Clone / Share (`.kuroko.json`)**:
   - Export any Topic App's Git repo + DB schema + Cron/Webhook definitions (stripped of private data & secrets) as a reusable Blueprint to clone for new topics or share with friends.
2. **Zero-Config HTTPS & Mesh Networking (`tsnet` / ACME)**:
   - Optional embedded **Tailscale (`tsnet`)** or Go **`autocert` (Let's Encrypt)** directly inside `cmd/kuroko` so self-hosters get instant private/public HTTPS URLs without external reverse-proxy config.
3. **Durable Background Task Queue (`FOR UPDATE SKIP LOCKED`) & Scheduled Full-Instance Backup**:
   - Resilient long-running builds/imports/research tasks that survive closed browser tabs, paired with automated nightly backups of Postgres + `/data` to NAS / S3 / Cloudflare R2.
4. **Auto Route Inspector (`/_meta/routes`) & Live Card Thumbnails**:
   - Automatic endpoint registry + interactive tester for generated Go Apps, and optional headless-browser thumbnail capture so Home Topic Cards show live visual previews of each app.
