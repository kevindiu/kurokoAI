package config

import (
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Config holds bootstrap server configuration loaded from environment variables.
type Config struct {
	Port           string
	DatabaseURL    string
	DataDir        string
	SocketDir      string
	RepoRoot       string
	GoBinary       string
	Password       string
	PublicBaseURL  string
	AppIdleTimeout time.Duration
	AppMemLimit    string
	OfflineBuild   bool
	// Bootstrap provider keys from env (used as defaults until overridden in DB settings)
	OpenAIKey      string
	AnthropicKey   string
	GeminiKey      string
	OpenRouterKey  string
	OllamaBaseURL  string
}

// Load reads environment variables with sensible defaults for local and Docker self-hosting.
func Load() (*Config, error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}

	dataDir := getEnv("DATA_DIR", filepath.Join(cwd, "data"))
	if !filepath.IsAbs(dataDir) {
		if abs, err := filepath.Abs(dataDir); err == nil {
			dataDir = abs
		}
	}

	repoRoot := getEnv("KUROKO_REPO_ROOT", cwd)
	if !filepath.IsAbs(repoRoot) {
		if abs, err := filepath.Abs(repoRoot); err == nil {
			repoRoot = abs
		}
	}

	idleMinutes := 10
	if v := os.Getenv("APP_IDLE_TIMEOUT_MINUTES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			idleMinutes = n
		}
	}

	offlineBuild := true
	if v := os.Getenv("KUROKO_OFFLINE_BUILD"); v == "false" || v == "0" {
		offlineBuild = false
	}

	cfg := &Config{
		Port:           getEnv("PORT", "8080"),
		DatabaseURL:    getEnv("DATABASE_URL", "postgres://kuroko:kuroko@localhost:5432/kuroko?sslmode=disable"),
		DataDir:        dataDir,
		SocketDir:      getEnv("SOCKET_DIR", "/tmp/kuroko/apps"),
		RepoRoot:       repoRoot,
		GoBinary:       getEnv("GO_BINARY", "go"),
		Password:       os.Getenv("KUROKO_PASSWORD"),
		PublicBaseURL:  os.Getenv("PUBLIC_BASE_URL"),
		AppIdleTimeout: time.Duration(idleMinutes) * time.Minute,
		AppMemLimit:    getEnv("APP_MEM_LIMIT", "128MiB"),
		OfflineBuild:   offlineBuild,
		OpenAIKey:      os.Getenv("OPENAI_API_KEY"),
		AnthropicKey:   os.Getenv("ANTHROPIC_API_KEY"),
		GeminiKey:      os.Getenv("GEMINI_API_KEY"),
		OpenRouterKey:  os.Getenv("OPENROUTER_API_KEY"),
		OllamaBaseURL:  getEnv("OLLAMA_BASE_URL", "http://localhost:11434/v1"),
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "apps"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "topics"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.SocketDir, 0o755); err != nil {
		return nil, err
	}

	return cfg, nil
}

// ProviderConfig represents configuration for one LLM provider.
type ProviderConfig struct {
	ID           string `json:"id"`            // openai, anthropic, gemini, openrouter, ollama, custom
	Name         string `json:"name"`          // Display name
	Kind         string `json:"kind"`          // openai, anthropic, gemini, openai_compat
	APIKey       string `json:"api_key"`       // Secret API key (masked when returned to UI)
	BaseURL      string `json:"base_url"`      // Custom base URL (OpenRouter, Ollama, vLLM, etc.)
	DefaultModel string `json:"default_model"` // Default model for this provider
	Enabled      bool   `json:"enabled"`
}

// FallbackRoute defines one backup provider/model pair tried automatically when the primary model fails.
type FallbackRoute struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// RoutingConfig maps harness roles to specific providers and models, plus resilience & prompt-caching controls.
type RoutingConfig struct {
	ChatProvider      string          `json:"chat_provider"`
	ChatModel         string          `json:"chat_model"`
	FastProvider      string          `json:"fast_provider"`
	FastModel         string          `json:"fast_model"`
	BuilderProvider   string          `json:"builder_provider"`
	BuilderModel      string          `json:"builder_model"`
	EmbeddingProvider string          `json:"embedding_provider"`
	EmbeddingModel    string          `json:"embedding_model"`
	Fallbacks         []FallbackRoute `json:"fallbacks,omitempty"`
	RetryAttempts     int             `json:"retry_attempts"`
	EnablePromptCache bool            `json:"enable_prompt_cache"`
}

// HarnessParams configures the core Agent ReAct execution loop, context budgeting, sub-agents, and MCP/HITL behavior.
type HarnessParams struct {
	MaxToolSteps             int      `json:"max_tool_steps"`
	MaxSubAgents             int      `json:"max_sub_agents"`
	SubAgentMaxSteps         int      `json:"sub_agent_max_steps"`
	CompactionTriggerRatio   float64  `json:"compaction_trigger_ratio"`
	CompactionKeepRecentMsgs int      `json:"compaction_keep_recent_msgs"`
	HistoryFetchLimit        int      `json:"history_fetch_limit"`
	MemoryInjectLimit        int      `json:"memory_inject_limit"`
	ToolOutputOffloadBytes   int      `json:"tool_output_offload_bytes"`
	ChatTemperature          *float64 `json:"chat_temperature,omitempty"`
	ChatMaxTokens            int      `json:"chat_max_tokens"`
	CustomSystemPrompt       string   `json:"custom_system_prompt"`
	MCPDeferredThreshold     int      `json:"mcp_deferred_threshold"`
	HITLApprovalTimeoutSec   int      `json:"hitl_approval_timeout_sec"`
	MaxInlineAttachments     int      `json:"max_inline_attachments"`
	MaxAttachmentMB          int      `json:"max_attachment_mb"`
}

// TopicParams configures automatic Omni-Inbox topic classification and mid-chat drift detection.
type TopicParams struct {
	CandidateTopicLimit      int     `json:"candidate_topic_limit"`
	DriftDetectionEnabled    bool    `json:"drift_detection_enabled"`
	DriftMinMessages         int     `json:"drift_min_messages"`
	DriftConfidenceThreshold float64 `json:"drift_confidence_threshold"`
	ClassifierTemperature    float64 `json:"classifier_temperature"`
}

// BuilderParams configures the Go Web App Builder Sub-Agent and deterministic QA sensors.
type BuilderParams struct {
	MaxBuildAttempts          int      `json:"max_build_attempts"`
	BuilderMaxTokens          int      `json:"builder_max_tokens"`
	BuilderTemperature        *float64 `json:"builder_temperature,omitempty"`
	CompileTimeoutSec         int      `json:"compile_timeout_sec"`
	SmokeTestTimeoutSec       int      `json:"smoke_test_timeout_sec"`
	OfflineBuild              bool     `json:"offline_build"`
	ASTSecurityScan           bool     `json:"ast_security_scan"`
	ForbiddenImports          []string `json:"forbidden_imports"`
	PreUpgradeDBSnapshot      bool     `json:"pre_upgrade_db_snapshot"`
	CustomBuilderInstructions string   `json:"custom_builder_instructions"`
}

// RuntimeParams configures subprocess execution, scale-to-zero, memory caps, circuit breakers, and rate limits.
type RuntimeParams struct {
	AppIdleTimeoutMin       int    `json:"app_idle_timeout_min"`
	AppMemLimit             string `json:"app_mem_limit"`
	AppPGMaxConns           int    `json:"app_pg_max_conns"`
	MaxBlobMB               int    `json:"max_blob_mb"`
	CircuitBreakerThreshold int    `json:"circuit_breaker_threshold"`
	CircuitBreakerWindowSec int    `json:"circuit_breaker_window_sec"`
	AIRPCRateLimitPerMin    int    `json:"ai_rpc_rate_limit_per_min"`
	NotifyRateLimitPerMin   int    `json:"notify_rate_limit_per_min"`
	CronJobTimeoutSec       int    `json:"cron_job_timeout_sec"`
	SQLQueryTimeoutSec      int    `json:"sql_query_timeout_sec"`
	SQLMaxRows              int    `json:"sql_max_rows"`
}

// RuntimeSettings is persisted in PostgreSQL settings table and editable live via the Settings UI.
type RuntimeSettings struct {
	Providers           []ProviderConfig `json:"providers"`
	Routing             RoutingConfig    `json:"routing"`
	ContextBudgetTokens int              `json:"context_budget_tokens"`
	AutoProposeApps     bool             `json:"auto_propose_apps"`
	DeveloperMode       bool             `json:"developer_mode"`
	RequireMCPApproval  bool             `json:"require_mcp_approval"`
	Harness             HarnessParams    `json:"harness"`
	Topic               TopicParams      `json:"topic"`
	Builder             BuilderParams    `json:"builder"`
	Runtime             RuntimeParams    `json:"runtime"`
}

// DefaultHarnessParams returns balanced defaults for the Agent Harness loop.
func DefaultHarnessParams() HarnessParams {
	return HarnessParams{
		MaxToolSteps:             8,
		MaxSubAgents:             4,
		SubAgentMaxSteps:         5,
		CompactionTriggerRatio:   0.75,
		CompactionKeepRecentMsgs: 10,
		HistoryFetchLimit:        80,
		MemoryInjectLimit:        12,
		ToolOutputOffloadBytes:   16384,
		ChatMaxTokens:            4096,
		MCPDeferredThreshold:     8,
		HITLApprovalTimeoutSec:   120,
		MaxInlineAttachments:     4,
		MaxAttachmentMB:          10,
	}
}

// DefaultTopicParams returns balanced defaults for Omni-Inbox routing and drift detection.
func DefaultTopicParams() TopicParams {
	return TopicParams{
		CandidateTopicLimit:      10,
		DriftDetectionEnabled:    true,
		DriftMinMessages:         4,
		DriftConfidenceThreshold: 0.78,
		ClassifierTemperature:    0.1,
	}
}

// DefaultBuilderParams returns balanced defaults for the Go App Builder and QA sensors.
func DefaultBuilderParams(offline bool) BuilderParams {
	return BuilderParams{
		MaxBuildAttempts:    4,
		BuilderMaxTokens:    12000,
		CompileTimeoutSec:   45,
		SmokeTestTimeoutSec: 5,
		OfflineBuild:        offline,
		ASTSecurityScan:     true,
		ForbiddenImports: []string{
			"os/exec",
			"syscall",
			"unsafe",
			"plugin",
			"net/rpc",
			"runtime/cgo",
			"debug/elf",
			"debug/macho",
		},
		PreUpgradeDBSnapshot: true,
	}
}

// DefaultRuntimeParams returns balanced defaults for subprocess guardrails and quotas.
func DefaultRuntimeParams(cfg *Config) RuntimeParams {
	idleMin := 10
	memLimit := "128MiB"
	if cfg != nil {
		if m := int(cfg.AppIdleTimeout.Minutes()); m > 0 {
			idleMin = m
		}
		if cfg.AppMemLimit != "" {
			memLimit = cfg.AppMemLimit
		}
	}
	return RuntimeParams{
		AppIdleTimeoutMin:       idleMin,
		AppMemLimit:             memLimit,
		AppPGMaxConns:           4,
		MaxBlobMB:               25,
		CircuitBreakerThreshold: 3,
		CircuitBreakerWindowSec: 60,
		AIRPCRateLimitPerMin:    20,
		NotifyRateLimitPerMin:   10,
		CronJobTimeoutSec:       180,
		SQLQueryTimeoutSec:      8,
		SQLMaxRows:              250,
	}
}

// Normalize fills in any zero-valued parameter fields with safe defaults (for backward compatibility with older stored JSON).
func (s *RuntimeSettings) Normalize(cfg *Config) {
	if s.ContextBudgetTokens <= 0 {
		s.ContextBudgetTokens = 64000
	}
	dh := DefaultHarnessParams()
	if s.Harness.MaxToolSteps <= 0 {
		s.Harness.MaxToolSteps = dh.MaxToolSteps
	} else if s.Harness.MaxToolSteps > 32 {
		s.Harness.MaxToolSteps = 32
	}
	if s.Harness.MaxSubAgents <= 0 {
		s.Harness.MaxSubAgents = dh.MaxSubAgents
	} else if s.Harness.MaxSubAgents > 8 {
		s.Harness.MaxSubAgents = 8
	}
	if s.Harness.SubAgentMaxSteps <= 0 {
		s.Harness.SubAgentMaxSteps = dh.SubAgentMaxSteps
	} else if s.Harness.SubAgentMaxSteps > 12 {
		s.Harness.SubAgentMaxSteps = 12
	}
	if s.Routing.RetryAttempts < 0 {
		s.Routing.RetryAttempts = 0
	} else if s.Routing.RetryAttempts > 5 {
		s.Routing.RetryAttempts = 5
	}
	if s.Harness.CompactionTriggerRatio <= 0 || s.Harness.CompactionTriggerRatio > 1 {
		s.Harness.CompactionTriggerRatio = dh.CompactionTriggerRatio
	}
	if s.Harness.CompactionKeepRecentMsgs <= 0 {
		s.Harness.CompactionKeepRecentMsgs = dh.CompactionKeepRecentMsgs
	}
	if s.Harness.HistoryFetchLimit <= 0 {
		s.Harness.HistoryFetchLimit = dh.HistoryFetchLimit
	}
	if s.Harness.MemoryInjectLimit <= 0 {
		s.Harness.MemoryInjectLimit = dh.MemoryInjectLimit
	}
	if s.Harness.ToolOutputOffloadBytes <= 0 {
		s.Harness.ToolOutputOffloadBytes = dh.ToolOutputOffloadBytes
	}
	if s.Harness.ChatMaxTokens <= 0 {
		s.Harness.ChatMaxTokens = dh.ChatMaxTokens
	}
	if s.Harness.MCPDeferredThreshold <= 0 {
		s.Harness.MCPDeferredThreshold = dh.MCPDeferredThreshold
	}
	if s.Harness.HITLApprovalTimeoutSec <= 0 {
		s.Harness.HITLApprovalTimeoutSec = dh.HITLApprovalTimeoutSec
	}
	if s.Harness.MaxInlineAttachments <= 0 {
		s.Harness.MaxInlineAttachments = dh.MaxInlineAttachments
	}
	if s.Harness.MaxAttachmentMB <= 0 {
		s.Harness.MaxAttachmentMB = dh.MaxAttachmentMB
	}

	dt := DefaultTopicParams()
	if s.Topic.CandidateTopicLimit <= 0 {
		s.Topic.CandidateTopicLimit = dt.CandidateTopicLimit
	}
	if s.Topic.DriftMinMessages <= 0 {
		s.Topic.DriftMinMessages = dt.DriftMinMessages
	}
	if s.Topic.DriftConfidenceThreshold <= 0 || s.Topic.DriftConfidenceThreshold > 1 {
		s.Topic.DriftConfidenceThreshold = dt.DriftConfidenceThreshold
	}

	offline := true
	if cfg != nil {
		offline = cfg.OfflineBuild
	}
	dbp := DefaultBuilderParams(offline)
	if s.Builder.MaxBuildAttempts <= 0 {
		s.Builder.MaxBuildAttempts = dbp.MaxBuildAttempts
	} else if s.Builder.MaxBuildAttempts > 10 {
		s.Builder.MaxBuildAttempts = 10
	}
	if s.Builder.BuilderMaxTokens <= 0 {
		s.Builder.BuilderMaxTokens = dbp.BuilderMaxTokens
	}
	if s.Builder.CompileTimeoutSec <= 0 {
		s.Builder.CompileTimeoutSec = dbp.CompileTimeoutSec
	}
	if s.Builder.SmokeTestTimeoutSec <= 0 {
		s.Builder.SmokeTestTimeoutSec = dbp.SmokeTestTimeoutSec
	}
	if s.Builder.ForbiddenImports == nil {
		s.Builder.ForbiddenImports = dbp.ForbiddenImports
	}

	dr := DefaultRuntimeParams(cfg)
	if s.Runtime.AppIdleTimeoutMin <= 0 {
		s.Runtime.AppIdleTimeoutMin = dr.AppIdleTimeoutMin
	}
	if s.Runtime.AppMemLimit == "" {
		s.Runtime.AppMemLimit = dr.AppMemLimit
	}
	if s.Runtime.AppPGMaxConns <= 0 {
		s.Runtime.AppPGMaxConns = dr.AppPGMaxConns
	} else if s.Runtime.AppPGMaxConns > 32 {
		s.Runtime.AppPGMaxConns = 32
	}
	if s.Runtime.MaxBlobMB <= 0 {
		s.Runtime.MaxBlobMB = dr.MaxBlobMB
	}
	if s.Runtime.CircuitBreakerThreshold <= 0 {
		s.Runtime.CircuitBreakerThreshold = dr.CircuitBreakerThreshold
	}
	if s.Runtime.CircuitBreakerWindowSec <= 0 {
		s.Runtime.CircuitBreakerWindowSec = dr.CircuitBreakerWindowSec
	}
	if s.Runtime.AIRPCRateLimitPerMin <= 0 {
		s.Runtime.AIRPCRateLimitPerMin = dr.AIRPCRateLimitPerMin
	}
	if s.Runtime.NotifyRateLimitPerMin <= 0 {
		s.Runtime.NotifyRateLimitPerMin = dr.NotifyRateLimitPerMin
	}
	if s.Runtime.CronJobTimeoutSec <= 0 {
		s.Runtime.CronJobTimeoutSec = dr.CronJobTimeoutSec
	}
	if s.Runtime.SQLQueryTimeoutSec <= 0 {
		s.Runtime.SQLQueryTimeoutSec = dr.SQLQueryTimeoutSec
	}
	if s.Runtime.SQLMaxRows <= 0 {
		s.Runtime.SQLMaxRows = dr.SQLMaxRows
	} else if s.Runtime.SQLMaxRows > 2000 {
		s.Runtime.SQLMaxRows = 2000
	}
}

// DefaultRuntimeSettings builds initial settings seeded from environment variables.
func DefaultRuntimeSettings(cfg *Config) RuntimeSettings {
	providers := []ProviderConfig{
		{
			ID:           "openai",
			Name:         "OpenAI",
			Kind:         "openai",
			APIKey:       cfg.OpenAIKey,
			DefaultModel: "gpt-4.1",
			Enabled:      cfg.OpenAIKey != "",
		},
		{
			ID:           "anthropic",
			Name:         "Anthropic (Claude)",
			Kind:         "anthropic",
			APIKey:       cfg.AnthropicKey,
			DefaultModel: "claude-sonnet-4-5",
			Enabled:      cfg.AnthropicKey != "",
		},
		{
			ID:           "gemini",
			Name:         "Google Gemini",
			Kind:         "gemini",
			APIKey:       cfg.GeminiKey,
			DefaultModel: "gemini-2.5-flash",
			Enabled:      cfg.GeminiKey != "",
		},
		{
			ID:           "openrouter",
			Name:         "OpenRouter",
			Kind:         "openai_compat",
			APIKey:       cfg.OpenRouterKey,
			BaseURL:      "https://openrouter.ai/api/v1",
			DefaultModel: "anthropic/claude-sonnet-4.5",
			Enabled:      cfg.OpenRouterKey != "",
		},
		{
			ID:           "ollama",
			Name:         "Ollama (Local)",
			Kind:         "openai_compat",
			APIKey:       "ollama",
			BaseURL:      cfg.OllamaBaseURL,
			DefaultModel: "qwen3:14b",
			Enabled:      false,
		},
	}

	// Pick first enabled provider as default active route
	activeProvider := "openai"
	activeModel := "gpt-4.1"
	fastModel := "gpt-4.1-mini"
	embProvider := ""
	embModel := ""

	for _, p := range providers {
		if p.Enabled {
			activeProvider = p.ID
			activeModel = p.DefaultModel
			switch p.ID {
			case "openai":
				fastModel = "gpt-4.1-mini"
				embProvider = "openai"
				embModel = "text-embedding-3-small"
			case "anthropic":
				fastModel = "claude-haiku-4-5"
			case "gemini":
				fastModel = "gemini-2.5-flash"
				embProvider = "gemini"
				embModel = "text-embedding-004"
			default:
				fastModel = p.DefaultModel
			}
			break
		}
	}

	return RuntimeSettings{
		Providers: providers,
		Routing: RoutingConfig{
			ChatProvider:      activeProvider,
			ChatModel:         activeModel,
			FastProvider:      activeProvider,
			FastModel:         fastModel,
			BuilderProvider:   activeProvider,
			BuilderModel:      activeModel,
			EmbeddingProvider: embProvider,
			EmbeddingModel:    embModel,
			RetryAttempts:     2,
			EnablePromptCache: true,
		},
		ContextBudgetTokens: 64000,
		AutoProposeApps:     true,
		DeveloperMode:       false,
		RequireMCPApproval:  true,
		Harness:             DefaultHarnessParams(),
		Topic:               DefaultTopicParams(),
		Builder:             DefaultBuilderParams(cfg.OfflineBuild),
		Runtime:             DefaultRuntimeParams(cfg),
	}
}

// FindProvider returns a provider config by ID.
func (s RuntimeSettings) FindProvider(id string) (ProviderConfig, bool) {
	for _, p := range s.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderConfig{}, false
}

// Masked returns a copy of RuntimeSettings with secret API keys masked for UI display.
func (s RuntimeSettings) Masked() RuntimeSettings {
	out := s
	out.Providers = make([]ProviderConfig, len(s.Providers))
	for i, p := range s.Providers {
		p.APIKey = MaskSecret(p.APIKey)
		out.Providers[i] = p
	}
	return out
}

// MaskSecret redacts an API key while preserving the first/last few chars for verification.
func MaskSecret(secret string) string {
	if secret == "" || secret == "ollama" {
		return secret
	}
	if len(secret) <= 8 {
		return "••••••••"
	}
	return secret[:4] + "••••••••" + secret[len(secret)-4:]
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
