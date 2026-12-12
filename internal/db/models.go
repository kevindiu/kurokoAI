package db

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Topic represents an auto-organized Topic Space containing conversations, memory, files, and an optional Go Web App.
type Topic struct {
	ID            uuid.UUID `json:"id"`
	Slug          string    `json:"slug"`
	Title         string    `json:"title"`
	Icon          string    `json:"icon"`
	Summary       string    `json:"summary"`
	Pinned        bool      `json:"pinned"`
	Archived      bool      `json:"archived"`
	AppStatus     string    `json:"app_status"` // none, building, ready, error
	AppVersion    int       `json:"app_version"`
	AppDBName     string    `json:"app_db_name,omitempty"`
	AppDBRole     string    `json:"-"`
	AppDBPass     string    `json:"-"`
	AppVisibility string    `json:"app_visibility"` // private, shared
	ShareToken    string    `json:"share_token,omitempty"`
	MessageCount  int       `json:"message_count"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ToolCall mirrors an LLM tool invocation persisted on an assistant message.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Message represents one turn in a topic's conversation.
type Message struct {
	ID         uuid.UUID       `json:"id"`
	TopicID    uuid.UUID       `json:"topic_id"`
	Role       string          `json:"role"` // user, assistant, tool, system
	Content    string          `json:"content"`
	ToolCalls  []ToolCall      `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Meta       json.RawMessage `json:"meta,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
}

// TopicMemory stores compacted summaries, extracted facts, and app state change events.
type TopicMemory struct {
	ID        uuid.UUID `json:"id"`
	TopicID   uuid.UUID `json:"topic_id"`
	Kind      string    `json:"kind"` // summary, fact, app_event
	Content   string    `json:"content"`
	Pinned    bool      `json:"pinned"`
	CreatedAt time.Time `json:"created_at"`
}

// GlobalMemory stores cross-topic personal preferences, profile facts, and standing rules
// injected into every Topic Space automatically.
type GlobalMemory struct {
	ID        uuid.UUID `json:"id"`
	Category  string    `json:"category"` // preference, profile, workflow, constraint
	Content   string    `json:"content"`
	Pinned    bool      `json:"pinned"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Skill defines a reusable Slash Command (/slug) with prompt template and optional system instructions.
type Skill struct {
	ID             uuid.UUID `json:"id"`
	Slug           string    `json:"slug"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	Icon           string    `json:"icon"`
	PromptTemplate string    `json:"prompt_template"` // supports {{input}} placeholder
	SystemPrompt   string    `json:"system_prompt"`
	AllowedTools   []string  `json:"allowed_tools"`
	Enabled        bool      `json:"enabled"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// AppVersion records each generated release of a Topic's Go Web App.
type AppVersion struct {
	ID        uuid.UUID `json:"id"`
	TopicID   uuid.UUID `json:"topic_id"`
	Version   int       `json:"version"`
	Changelog string    `json:"changelog"`
	BuildLog  string    `json:"build_log"`
	Status    string    `json:"status"` // ready, failed, rolled_back
	CreatedAt time.Time `json:"created_at"`
}

// MCPServer stores configuration for an external MCP server.
type MCPServer struct {
	ID           uuid.UUID         `json:"id"`
	Name         string            `json:"name"`
	Transport    string            `json:"transport"` // stdio, http
	CommandOrURL string            `json:"command_or_url"`
	Args         []string          `json:"args"`
	Env          map[string]string `json:"env"`
	Enabled      bool              `json:"enabled"`
	CreatedAt    time.Time         `json:"created_at"`
}

// TopicFile tracks user-uploaded files (CSV, images, PDFs, text) attached to a Topic Space.
type TopicFile struct {
	ID        uuid.UUID `json:"id"`
	TopicID   uuid.UUID `json:"topic_id"`
	Filename  string    `json:"filename"`
	MimeType  string    `json:"mime_type"`
	SizeBytes int64     `json:"size_bytes"`
	DiskPath  string    `json:"-"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
}

// TopicDBCredentials holds the provisioned isolated Postgres database credentials for a topic app.
type TopicDBCredentials struct {
	DBName string
	Role   string
	Pass   string
	DSN    string
}

// TableSchema describes a table inside a topic's isolated PostgreSQL database.
type TableSchema struct {
	Schema   string         `json:"schema"`
	Table    string         `json:"table"`
	Columns  []ColumnSchema `json:"columns"`
	RowCount int64          `json:"row_count"`
}

// ColumnSchema describes one column of a table.
type ColumnSchema struct {
	Name     string `json:"name"`
	DataType string `json:"data_type"`
	Nullable bool   `json:"nullable"`
}

// TopicJob represents a scheduled cron job scoped to a Topic Space.
type TopicJob struct {
	ID         uuid.UUID  `json:"id"`
	TopicID    uuid.UUID  `json:"topic_id"`
	Name       string     `json:"name"`
	CronExpr   string     `json:"cron_expr"`
	ActionType string     `json:"action_type"` // agent_prompt, app_webhook
	Payload    string     `json:"payload"`     // prompt text or relative app route (e.g. /_cron/sync)
	NotifyOn   string     `json:"notify_on"`   // none, error, always
	Enabled    bool       `json:"enabled"`
	LastRunAt  *time.Time `json:"last_run_at,omitempty"`
	NextRunAt  *time.Time `json:"next_run_at,omitempty"`
	LastStatus string     `json:"last_status"`
	CreatedAt  time.Time  `json:"created_at"`
}

// TopicJobRun records a single execution of a TopicJob.
type TopicJobRun struct {
	ID         uuid.UUID  `json:"id"`
	JobID      uuid.UUID  `json:"job_id"`
	TopicID    uuid.UUID  `json:"topic_id"`
	Status     string     `json:"status"` // running, success, error
	Output     string     `json:"output"`
	DurationMs int64      `json:"duration_ms"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// TopicSecret represents an AES-GCM encrypted env secret scoped to a single Topic App.
type TopicSecret struct {
	ID        uuid.UUID `json:"id"`
	TopicID   uuid.UUID `json:"topic_id"`
	Key       string    `json:"key"`
	Value     string    `json:"value,omitempty"` // masked when sent to UI; decrypted when injected into subprocess
	UpdatedAt time.Time `json:"updated_at"`
}

// TopicWebhook represents an inbound webhook URL (/hooks/{slug}/{token}) for external triggers.
type TopicWebhook struct {
	ID              uuid.UUID  `json:"id"`
	TopicID         uuid.UUID  `json:"topic_id"`
	Name            string     `json:"name"`
	Token           string     `json:"token"`
	ActionType      string     `json:"action_type"` // agent_prompt, app_webhook
	TargetPath      string     `json:"target_path"` // relative app route or prompt template
	Enabled         bool       `json:"enabled"`
	TriggerCount    int64      `json:"trigger_count"`
	LastTriggeredAt *time.Time `json:"last_triggered_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

// LLMUsage records token usage, latency, and estimated cost for every LLM invocation.
type LLMUsage struct {
	ID               uuid.UUID  `json:"id"`
	TopicID          *uuid.UUID `json:"topic_id,omitempty"`
	Provider         string     `json:"provider"`
	Model            string     `json:"model"`
	Role             string     `json:"role"`
	PromptTokens     int64      `json:"prompt_tokens"`
	CompletionTokens int64      `json:"completion_tokens"`
	EstCostUSD       float64    `json:"est_cost_usd"`
	LatencyMs        int64      `json:"latency_ms"`
	CreatedAt        time.Time  `json:"created_at"`
}

// UsageSummary aggregates LLM usage across models/topics.
type UsageSummary struct {
	TotalPromptTokens     int64            `json:"total_prompt_tokens"`
	TotalCompletionTokens int64            `json:"total_completion_tokens"`
	TotalEstCostUSD       float64          `json:"total_est_cost_usd"`
	TotalCalls            int64            `json:"total_calls"`
	ByModel               []ModelUsageRow  `json:"by_model"`
	ByTopic               []TopicUsageRow  `json:"by_topic"`
}

type ModelUsageRow struct {
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	Calls            int64   `json:"calls"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	EstCostUSD       float64 `json:"est_cost_usd"`
}

type TopicUsageRow struct {
	TopicID          string  `json:"topic_id"`
	TopicTitle       string  `json:"topic_title"`
	Calls            int64   `json:"calls"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	EstCostUSD       float64 `json:"est_cost_usd"`
}

// NotificationChannel configures an outbound push channel (Telegram, Discord, Slack, ntfy, or Webhook).
type NotificationChannel struct {
	ID        uuid.UUID         `json:"id"`
	Name      string            `json:"name"`
	Kind      string            `json:"kind"` // telegram, discord, slack, ntfy, webhook
	Config    map[string]string `json:"config"`
	Enabled   bool              `json:"enabled"`
	CreatedAt time.Time         `json:"created_at"`
}

// AuditLog records security-sensitive actions across the personal kurokoAI instance.
type AuditLog struct {
	ID        uuid.UUID  `json:"id"`
	TopicID   *uuid.UUID `json:"topic_id,omitempty"`
	Actor     string     `json:"actor"` // owner, app:<slug>, webhook, system
	Action    string     `json:"action"`
	Target    string     `json:"target"`
	Detail    string     `json:"detail"`
	IP        string     `json:"ip"`
	CreatedAt time.Time  `json:"created_at"`
}

// TopicSubscription links events published by one Topic Space to an action in another Topic Space.
type TopicSubscription struct {
	ID              uuid.UUID `json:"id"`
	SourceTopicID   uuid.UUID `json:"source_topic_id"`
	SourceTopicSlug string    `json:"source_topic_slug,omitempty"`
	EventType       string    `json:"event_type"` // e.g. "expense.added" or "*"
	TargetTopicID   uuid.UUID `json:"target_topic_id"`
	TargetTopicSlug string    `json:"target_topic_slug,omitempty"`
	TargetAction    string    `json:"target_action"`  // app_webhook, agent_prompt
	TargetPayload   string    `json:"target_payload"` // route like /_events or instruction prompt
	Enabled         bool      `json:"enabled"`
	DeliveryCount   int64     `json:"delivery_count"`
	CreatedAt       time.Time `json:"created_at"`
}

// TopicEvent records an event emitted onto the cross-topic Event Bus.
type TopicEvent struct {
	ID             uuid.UUID       `json:"id"`
	SourceTopicID  uuid.UUID       `json:"source_topic_id"`
	EventType      string          `json:"event_type"`
	Payload        json.RawMessage `json:"payload"`
	DeliveredCount int             `json:"delivered_count"`
	CreatedAt      time.Time       `json:"created_at"`
}
