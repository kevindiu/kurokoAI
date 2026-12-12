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
	CreatedAt time.Time `json:"created_at"`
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
