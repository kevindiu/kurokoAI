package llm

import (
	"context"
	"encoding/json"
)

// Role identifies the workload purpose so the harness can route to the best model.
type Role string

const (
	RoleChat      Role = "chat"
	RoleFast      Role = "fast"
	RoleBuilder   Role = "builder"
	RoleEmbedding Role = "embedding"
)

// Attachment holds multimodal binary data (e.g., receipt photo, screenshot, PDF) sent with a user message.
type Attachment struct {
	Filename string
	MimeType string
	Data     []byte
}

// Message is a provider-agnostic conversation message.
type Message struct {
	Role        string       `json:"role"` // system, user, assistant, tool
	Content     string       `json:"content"`
	Attachments []Attachment `json:"-"`
	ToolCalls   []ToolCall   `json:"tool_calls,omitempty"`
	ToolCallID  string       `json:"tool_call_id,omitempty"`
	ToolName    string       `json:"tool_name,omitempty"`
}

// ToolCall represents a model-requested tool invocation.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolDef describes a tool exposed to the model using JSON Schema.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Request is a unified generation request across all LLM providers.
type Request struct {
	Model       string
	System      string
	Messages    []Message
	Tools       []ToolDef
	MaxTokens   int
	Temperature *float64
	JSONMode    bool
	EnableCache bool
}

// StreamEvent is emitted incrementally while streaming a model response.
type StreamEvent struct {
	TextDelta      string
	ReasoningDelta string
	Done           bool
}

// Response is the final assembled result of a generation call.
type Response struct {
	Text             string
	Reasoning        string
	ToolCalls        []ToolCall
	PromptTokens     int64
	CompletionTokens int64
	Model            string
}

// Provider is implemented by OpenAI, Anthropic, Gemini, and OpenAI-compatible adapters.
type Provider interface {
	ID() string
	Generate(ctx context.Context, req Request, onStream func(StreamEvent)) (*Response, error)
	Embed(ctx context.Context, model string, texts []string) ([][]float32, error)
	Test(ctx context.Context, model string) error
}
