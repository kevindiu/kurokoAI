# kurokoAI — Architecture & Design Document

> **Vision**: A personal, self-hosted AI Harness where anyone can simply start chatting—with zero setup—and the system automatically organizes conversations into living **Topic Spaces** and builds, verifies, hosts, and evolves dedicated **Go Web Apps** running inside the Harness container, backed by isolated per-topic **PostgreSQL 18** databases/schemas, and exposed seamlessly at `https://<domain>/apps/<topic-slug>/`.

---

## 1. Design Principles (2026 State-of-the-Art)

1. **The Harness is the Product**: LLMs are stateless reasoning engines; `kurokoAI` owns orchestration, context budgeting, durable state, deterministic verification, and security boundaries.
2. **Guides (Feedforward) + Sensors (Feedback)**:
   - **Guides**: Every generated Topic App follows a strict contract (`pkg/appkit` + template specification + scoped instructions) so LLMs produce reliable, uniform, high-craft Go apps on the first try.
   - **Sensors**: Before exposing any URL, the harness runs mechanical verification (`go vet` -> `go build` -> subprocess boot -> `/_health` & `/` HTTP smoke test), feeding compiler/runtime errors back into the builder loop for automatic self-healing.
3. **Zero-Friction, Everyday UX (Progressive Disclosure)**:
   - Non-technical users see a clean **Omni-Chat** input, visual **Topic Cards**, and a side-by-side **Live App Preview**.
   - Technical controls (Agent trace steps, raw tool calls, generated source code, DB schema inspector, MCP servers, token budgets) live behind an optional **Developer Mode** toggle.
4. **Single Harness Container + Multi-Purpose PostgreSQL 18 Engine**:
   - All generated Topic Go Apps run as managed child processes inside the **same `kuroko` container** (no Docker-in-Docker, no separate app containers, zero Node.js at runtime).
   - **PostgreSQL 18 (`pgvector/pgvector:pg18`)** serves as the unified data powerhouse:
     - Main Harness uses database `kuroko` (relational metadata + `pgvector` HNSW semantic search for auto-topic routing & memory).
     - Each Topic Space gets its **own isolated Postgres database & dedicated restricted role** (`kuroko_app_<id>`), inside which the generated app can freely create **custom schemas**, relational tables, `JSONB` documents, full-text search indexes (`tsvector`/`pg_trgm`), `vector` columns, and `LISTEN`/`NOTIFY` real-time events!
5. **All Mainstream LLM Providers First-Class**:
   - Native official Go SDKs for **OpenAI**, **Anthropic**, **Google Gemini**, plus OpenAI-compatible support for **OpenRouter**, **Ollama**, **DeepSeek**, **vLLM**, and custom endpoints—with role-based model routing (Fast Model vs. Primary/Builder Model + Embeddings).

---

## 2. High-Level System Architecture

```mermaid
flowchart TD
    User["User Browser / Mobile PWA"] -->|"HTTPS :8080"| Router["Main Go HTTP Server"]

    subgraph HarnessContainer["kurokoAI Harness Container (Single App Container)"]
        Router -->|"/"| ShellUI["Embedded React 19 + shadcn/ui Shell"]
        Router -->|"/assets/*"| StaticAssets["Shared Datastar v1 + AppKit CSS"]
        Router -->|"/api/ag-ui/*"| AGUI["AG-UI SSE Event Stream API"]
        Router -->|"/api/*"| CoreAPI["Topics, Settings, MCP & Rollback API"]
        Router -->|"/apps/{slug}/*"| AppProxy["Dynamic Reverse Proxy (StripPrefix + Scale-to-Zero)"]

        AGUI --> Orchestrator["Agent Harness Orchestrator"]
        Orchestrator --> TopicRouter["Auto-Topic Classifier (pgvector + Fast LLM)"]
        Orchestrator --> ContextMgr["Context Budgeter (Compaction + Offloading)"]
        Orchestrator --> LLMHub["Unified Multi-Provider LLM Router"]
        Orchestrator --> ToolReg["Tool Registry + Official MCP Go Client"]
        Orchestrator --> AppBuilder["App Builder Sub-Agent + QA Sensors"]
        AppBuilder --> DBProv["Postgres DB & Role Provisioner"]

        AppBuilder -->|"Write + go build (<1s)"| AppFS["/data/apps/{slug}/releases/vN"]
        AppBuilder -->|"Atomic Swap & Reload"| ProcMgr["Subprocess Manager (Unix Sockets)"]
        AppProxy -->|"Unix Socket HTTP"| ProcMgr

        ProcMgr --> App1["Go Subprocess: /tmp/kuroko/apps/tokyo-trip.sock"]
        ProcMgr --> App2["Go Subprocess: /tmp/kuroko/apps/budget.sock"]
        App1 -.->|"State Sync / _meta/state"| Orchestrator
    end

    subgraph PostgresService["PostgreSQL 18 + pgvector"]
        MainDB["DB: kuroko (Harness State + pgvector HNSW)"]
        TopicDB1["DB: kuroko_app_tokyo (Owned by role_tokyo, Custom Schemas/JSONB/FTS/Vector)"]
        TopicDB2["DB: kuroko_app_budget (Owned by role_budget, Custom Schemas/JSONB/FTS/Vector)"]
    end

    TopicRouter --> MainDB
    Orchestrator --> MainDB
    DBProv -->|"CREATE ROLE / CREATE DATABASE"| PostgresService
    App1 -->|"Least-Privilege Role"| TopicDB1
    App2 -->|"Least-Privilege Role"| TopicDB2
    Orchestrator -.->|"Read-Only Introspection"| TopicDB1
    LLMHub --> Providers["OpenAI / Anthropic / Gemini / OpenRouter / Ollama"]
```

---

## 3. Technology Stack (Latest 2026)

| Layer | Technology / Library | Rationale |
|---|---|---|
| **Language & Runtime** | **Go 1.25+ / 1.27** (`net/http` enhanced routing) | High concurrency, native `httputil.ReverseProxy`, sub-second offline compiles, single-binary harness. |
| **Database & Vector Engine** | **PostgreSQL 18 (`pgvector/pgvector:pg18`)** + **`github.com/jackc/pgx/v5` (`pgxpool`)** + **`github.com/pgvector/pgvector-go`** | Industry-leading Go Postgres driver (`pgx/v5`). Supports relational SQL, `JSONB`, full-text search (`tsvector`/`pg_trgm`), `pgvector` HNSW similarity search, `LISTEN`/`NOTIFY` pub/sub, and engine-level per-topic DB/schema/role isolation. |
| **LLM Providers** | `github.com/openai/openai-go`, `github.com/anthropics/anthropic-sdk-go`, `google.golang.org/genai` | Official, strongly typed provider SDKs unified behind `internal/llm`. OpenRouter, Ollama, DeepSeek, Groq, and local OpenAI-compatible servers route cleanly via `openai-go` custom base URL. |
| **MCP Integration** | `github.com/modelcontextprotocol/go-sdk` | Official Go MCP SDK (Google + Anthropic) supporting latest stateless & stdio transports for universal tool extensibility. |
| **Harness <-> Shell Protocol** | **AG-UI inspired SSE Event Stream** | Real-time streaming of text deltas, topic routing decisions, tool invocations, build progress, HITL approvals, and app-ready events. |
| **Main Shell UI** | **React 19 + TypeScript + Vite + Tailwind CSS v4 + shadcn/ui** | Best-in-class consumer UX (Omni-Chat, Topic Cards Home, Split-View App Canvas, Markdown, Settings). Compiled at build time and embedded via `//go:embed` (zero Node.js at runtime). |
| **Generated Topic Apps** | **Pure Go (`net/http` + `html/template`) + `pkg/appkit` + `pgxpool` + Datastar v1 + Pre-compiled AppKit UI CSS** | **Zero Node.js / npm needed to generate apps.** Datastar v1 gives reactive client signals (`data-signals`, `data-bind`) and real-time SSE DOM morphing (`datastar-patch-elements`) with a single local `<script>` served from `/assets/datastar.js`. |
| **Deployment** | `docker-compose.yml` (`kuroko` single harness container + `postgres` `pgvector/pgvector:pg18`) | 1-command self-host startup (or point `DATABASE_URL` to your existing PostgreSQL server). Fronted by Caddy / Tailscale Serve / Cloudflare Tunnel for HTTPS. |

---

## 4. Core Subsystems Deep Dive

### 4.1 Per-Topic PostgreSQL Provisioning & Multi-Purpose Data Layer
Instead of forcing every Topic App into a rigid schema, `kurokoAI` leverages PostgreSQL 18 as a multi-model engine:
1. **Main Harness DB (`kuroko`)**:
   - Enables `CREATE EXTENSION IF NOT EXISTS vector;` and `pg_trgm`.
   - Stores topics, messages, compacted memories, `pgvector` embeddings, settings, MCP configs, and app release metadata.
2. **Automatic Per-Topic Database & Role Provisioner (`internal/db/provisioner.go`)**:
   - When a topic builds its first Web App, the Harness automatically provisions:
     - Dedicated role: `kuroko_app_<short_id>` with a cryptographically random password (`LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE`).
     - Dedicated database: `kuroko_app_<short_id>` owned by `kuroko_app_<short_id>`.
     - Pre-enabled extensions inside that topic DB (`vector`, `pg_trgm`, `uuid-ossp`/`pgcrypto` where available) so the generated app can immediately use relational tables, `JSONB`, full-text search, or vector search!
     - Strict engine-level isolation: `REVOKE ALL ON DATABASE kuroko FROM PUBLIC;` and `REVOKE CONNECT` on sibling topic databases, guaranteeing a generated app can **never** read the main Harness DB (API keys, conversations) or another topic's data.
   - Inside its own database, the Topic App has full owner rights to create **arbitrary schemas** (`CREATE SCHEMA analytics;`, `CREATE SCHEMA app;`, etc.), tables, views, triggers, and `LISTEN`/`NOTIFY` channels tailored to the user's exact problem.
3. **Clean Teardown**: Deleting a Topic Space cleanly terminates active connections to `kuroko_app_<short_id>`, drops the database, and drops the role.

### 4.2 Auto-Topic Classification & Topic Spaces
Every user message from the **Omni-Inbox** flows through a fast, deterministic-first + LLM-assisted classifier:
1. **Explicit Context**: If the user is already inside a Topic Space, stay in that topic unless **Topic Drift** is detected (in which case the UI offers a non-intrusive 1-click chip: *"Move to new topic?"*).
2. **Omni-Inbox Routing**:
   - Compute embedding of the user prompt and query `topics` via **Postgres `pgvector` cosine distance (`<=>`)** (gracefully falls back to `pg_trgm` + topic summaries if no embedding model is configured).
   - Fast LLM evaluates the top-K candidate topics and returns structured JSON:
     - `action`: `"attach"` (`topic_id`) or `"create"` (`title`, `slug`, `icon`, `summary`)
     - `confidence`: `0.0–1.0`
3. **Human Controls**: Rename, merge two topics, split messages into a new topic, pin, or archive topics at any time.

### 4.3 Agent Harness Execution Loop
Designed around 2026 Harness Engineering best practices:
- **Context Budgeting**:
  - Tracks prompt token usage per turn.
  - Triggers **Active Compaction** at ~75–80% budget, distilling older turns into durable `topic_memories` (indexed with `pgvector`) while keeping recent turns intact.
  - **Response Offloading**: Large tool outputs (>16 KB) are offloaded to `/data/topics/<id>/scratch/` with a concise preview + pointer returned to the model.
- **Deferred Tool Loading**:
  - Core tools (`build_topic_app`, `inspect_topic_app`, `query_topic_db`, `save_memory`, `search_memory`, `web_fetch`) are always ready.
  - Connected MCP server tools are indexed and loaded on demand when relevant.
- **Role-Based Model Routing**:
  - `fast`: Topic classification, title/slug generation, context compaction.
  - `chat`: General conversation, planning, tool orchestration.
  - `builder`: Generating and self-healing Go Topic Web Apps.
  - `embedding`: Vector embeddings for `pgvector` topic routing & memory search.

### 4.4 Dynamic Go Micro-App Engine (Same Container, Sub-Path `/apps/<slug>/`)

#### A. Standardized `pkg/appkit` Contract (Feedforward Guide)
Every generated Topic App lives in `/data/apps/<slug>/releases/v<N>/src/` and imports the pre-cached local `github.com/kevindiu/kurokoAI/pkg/appkit` package:
- `appkit.NewApp(cfg)` / `app.Run()`:
  - Reads `APP_SOCKET`, `APP_BASE_PATH`, `APP_DATABASE_URL`, `APP_TOKEN`, `HARNESS_INTERNAL_URL`.
  - Connects to the topic's isolated PostgreSQL database via `pgxpool` (`app.PG()`).
  - Listens on the Unix Domain Socket (`APP_SOCKET`), handles `SIGTERM` gracefully, and auto-registers `GET /_health` and `GET /_meta/state`.
- `app.BasePath()` & `app.URL(path)`: Ensures every HTML link, form, and Datastar `@get`/`@post` action resolves cleanly under `/apps/<slug>/...`.
- `app.RenderPage(w, title, bodyHTML)` / `app.SSE(w, r)`:
  - Wraps UI in a crisp, responsive layout loading local `/assets/datastar.js` and `/assets/appkit.css` (zero CDN/Node required!).
  - Provides **Datastar v1** SSE helpers (`PatchElements`, `PatchSignals`).
- `app.EmitStateChange(summary, payload)`: Notifies the Harness when the user interacts with the Web App.

#### B. Sub-Second Build & Auto-QA Pipeline (Feedback Sensors)
```mermaid
sequenceDiagram
    participant U as User
    participant C as Chat Agent
    participant B as App Builder Sub-Agent
    participant DB as Postgres Provisioner
    participant S as QA Sensors (Go Toolchain)
    participant P as Process Manager & Proxy

    U->>C: "幫我整理東京 5 日行程同計埋預算"
    C->>B: Invoke build_topic_app(topic, spec)
    B->>DB: Ensure isolated DB & Role (kuroko_app_tokyo)
    B->>B: Generate main.go using pkg/appkit + pgx/v5 + Datastar v1
    B->>S: Run go vet && go build -o app.bin
    alt Compile Error
        S-->>B: Compiler diagnostics
        B->>B: Auto-fix Go code (up to 3 retries)
    end
    B->>S: Boot candidate binary on temp Unix socket with APP_DATABASE_URL
    S->>S: Probe GET /_health (200) & GET / (200, valid HTML)
    S-->>B: Verification passed!
    B->>P: Atomic swap current -> vN & register /apps/tokyo-trip/
    P-->>C: Live URL ready: /apps/tokyo-trip/
    C-->>U: Stream reply + open Live App Preview in Split View
```

#### C. Subprocess Lifecycle & Scale-to-Zero Proxy
- **Zero Port Conflicts**: Each running app binds `/tmp/kuroko/apps/<slug>.sock`.
- **On-Demand Cold Start (~25ms)**: Incoming requests to `/apps/<slug>/...` wake the Go binary if stopped, wait for `/_health` over Unix socket, and proxy via `httputil.ReverseProxy` with `http.StripPrefix("/apps/"+slug, ...)`.
- **Idle Auto-Sleep**: Background reaper stops idle apps (>10m) via `SIGTERM`, releasing both RAM and Postgres pool connections (`pgxpool` configured with small `MaxConns=4` per app so hundreds of topics never exhaust Postgres connections!).
- **Instant Versioning & Rollback**: Switching `current` back to `releases/v<N-1>` and restarting takes <50ms.

#### D. Chat <-> Web App Two-Way Sync
1. **App -> Chat**:
   - The Harness reads `GET /_meta/state` from the running app AND exposes a built-in read-only `query_topic_db` tool (connecting to `kuroko_app_<id>` in `READ ONLY` transaction mode) so the Chat Agent can inspect any schema/table the app created!
2. **Chat -> App**:
   - **Data updates**: Chat Agent can call the app's HTTP endpoints or mutate data and trigger live Datastar SSE refresh.
   - **App evolution**: Chat Agent invokes `build_topic_app` with the existing source + requested changes, runs migrations (`CREATE TABLE IF NOT EXISTS` / `ALTER TABLE ...`), verifies, and hot-swaps!

---

## 5. Security Model (Same-Domain Sub-Path `/apps/<slug>/`)

1. **Database Engine Isolation**: Every Topic App connects with its own least-privilege Postgres role (`kuroko_app_<id>`), completely blocked from `kuroko` (main harness DB) and all sibling topic DBs.
2. **Secret Isolation**: Child Go subprocesses **never** inherit LLM API keys or master encryption keys; they receive only `APP_SOCKET`, `APP_BASE_PATH`, `APP_DATABASE_URL` (scoped role), `APP_TOKEN`, and `HARNESS_INTERNAL_URL`.
3. **API Auth & CSRF Separation**:
   - Main Harness API (`/api/*`) enforces `X-Kuroko-Client: shell` + session/CSRF validation.
   - Optional Personal Password/PIN login (`KUROKO_PASSWORD` env var; disabled if unset for frictionless local use), with per-app shareable links (`/apps/<slug>/?share=<token>`).
4. **Strict CSP on `/apps/<slug>/`**: Reverse proxy attaches a strict `Content-Security-Policy` header preventing unauthorized external exfiltration.

---

## 6. Main Harness Schema (Database: `kuroko`)

- `settings`: `key TEXT PRIMARY KEY`, `value JSONB NOT NULL`, `updated_at TIMESTAMPTZ`.
- `topics`: `id UUID PRIMARY KEY`, `slug TEXT UNIQUE NOT NULL`, `title TEXT`, `icon TEXT`, `summary TEXT`, `pinned BOOLEAN`, `archived BOOLEAN`, `app_status TEXT`, `app_version INT`, `app_db_name TEXT`, `app_db_role TEXT`, `app_db_pass TEXT`, `app_visibility TEXT`, `share_token TEXT`, `embedding vector(1536)` (nullable/dynamic dimension via `vector`), `created_at TIMESTAMPTZ`, `updated_at TIMESTAMPTZ`.
- `messages`: `id UUID PRIMARY KEY`, `topic_id UUID REFERENCES topics(id) ON DELETE CASCADE`, `role TEXT`, `content TEXT`, `tool_calls JSONB`, `tool_call_id TEXT`, `meta JSONB`, `created_at TIMESTAMPTZ`.
- `topic_memories`: `id UUID PRIMARY KEY`, `topic_id UUID REFERENCES topics(id) ON DELETE CASCADE`, `kind TEXT`, `content TEXT`, `embedding vector`, `created_at TIMESTAMPTZ`.
- `app_versions`: `id UUID PRIMARY KEY`, `topic_id UUID REFERENCES topics(id) ON DELETE CASCADE`, `version INT`, `changelog TEXT`, `build_log TEXT`, `status TEXT`, `created_at TIMESTAMPTZ`.
- `mcp_servers`: `id UUID PRIMARY KEY`, `name TEXT UNIQUE`, `transport TEXT`, `command_or_url TEXT`, `args JSONB`, `env JSONB`, `enabled BOOLEAN`, `created_at TIMESTAMPTZ`.

*(Note: Using unpinned `vector` column type in Postgres/pgvector supports any embedding model dimension—768 for Ollama/Nomic, 1536 for OpenAI, 3072 for Gemini—without breaking when switching providers!)*

---

## 7. Repository Directory Structure

```text
kurokoAI/
├── cmd/kuroko/main.go               # Single entrypoint (HTTP server, migrations, graceful shutdown)
├── pkg/appkit/                      # Shared Go SDK imported by every generated Topic App
│   ├── app.go                       # Unix socket server, base path, /_health, /_meta/state
│   ├── pg.go                        # pgxpool helper (small pool per micro-app, schema helpers)
│   ├── sse.go                       # Datastar v1 SSE PatchElements / PatchSignals helpers
│   ├── layout.go                    # Clean default HTML shell loading /assets/datastar.js & appkit.css
│   └── sync.go                      # NotifyHarness state sync client
├── internal/
│   ├── config/                      # Env config + DB-backed runtime settings
│   ├── db/                          # pgx/v5 pool, migrations, pgvector queries, Per-Topic DB/Role Provisioner
│   ├── llm/                         # Unified Provider interface + OpenAI, Anthropic, Gemini, Compat/Ollama
│   ├── mcp/                         # Official modelcontextprotocol/go-sdk client manager
│   ├── topic/                       # Auto-topic classifier (pgvector + fast LLM), drift detection, merge/split
│   ├── harness/                     # Agent execution loop, context compaction, AG-UI SSE emitter, tools
│   ├── builder/                     # App Builder Sub-Agent, Go+PG+Datastar guides, QA sensors (vet/build/smoke)
│   ├── runtime/                     # Subprocess Manager, Unix Socket dialer, Scale-to-Zero Reverse Proxy
│   └── server/                      # Main HTTP router, REST API, AG-UI SSE endpoint, optional PIN auth, embedded UI
├── web/                             # React 19 + Vite + Tailwind v4 + shadcn/ui Main Shell
│   ├── src/
│   │   ├── components/              # OmniChat, TopicSidebar, TopicHome, SplitAppView, SettingsDialog
│   │   ├── hooks/                   # useAGUIStream, useTopics
│   │   └── App.tsx
│   └── embed.go                     # //go:embed dist/* + shared /assets/* (datastar.js, appkit.css)
├── docs/DESIGN.md                   # This design document
├── Dockerfile                       # Single Harness container (Node builds UI -> Go + warmed build cache)
├── docker-compose.yml               # kuroko + postgres (pgvector/pgvector:pg18)
└── Makefile                         # dev, build, test, up, down
```

---

## 8. Phased Implementation Plan

### Phase 1 — Foundation & End-to-End MVP
1. **Go Module, PostgreSQL 18 Store & Provisioner**: Initialize Go 1.27 module, `pgx/v5` + `pgvector-go` connection pool, SQL migrations, and **Per-Topic Database/Role/Schema Provisioner** (`CREATE ROLE`, `CREATE DATABASE`, extension setup, safe teardown).
2. **Multi-Provider LLM Layer**: Unified `llm.Provider` with streaming + tool calling + embeddings for **OpenAI**, **Anthropic**, **Google Gemini**, **OpenRouter**, and **Ollama / OpenAI-Compatible**.
3. **`pkg/appkit` + Subprocess Runtime & Sub-Path Proxy**: Build `pkg/appkit` (Unix socket + `pgxpool` + Datastar v1 SSE + layout), `ProcessManager` with Scale-to-Zero & rollback, and `/apps/{slug}/` Reverse Proxy with CSP & secret isolation.
4. **Auto-Topic Router + Agent Harness + App Builder Sub-Agent + MCP**:
   - Omni-Inbox automatic topic classification (`pgvector` + Fast LLM).
   - Harness loop with context compaction, AG-UI SSE streaming, `query_topic_db` read-only introspection, and official `modelcontextprotocol/go-sdk` MCP bridge.
   - App Builder Sub-Agent with `go vet` -> `go build` -> HTTP smoke-test auto-healing loop + Chat <-> App sync.
5. **Main Shell UI (React 19 + Tailwind v4 + shadcn/ui)**:
   - Clean, everyday-user interface: Home Omni-Chat + Visual Topic Cards + Split-View (Chat + Live `/apps/<slug>/` preview + Open/Copy URL + Share toggle + Version Rollback) + Provider & MCP Settings + Developer Mode trace toggle.
   - Embed into Go binary + bundle local Datastar v1 & AppKit CSS.
6. **Container Packaging & Verification**:
   - Multi-stage `Dockerfile` (pre-warmed Go build cache including `pgx/v5` + `pkg/appkit`) + `docker-compose.yml` (`pgvector/pgvector:pg18`).
   - Automated tests (store, topic provisioner, subprocess proxy, builder QA pipeline, full Go + Frontend build).
