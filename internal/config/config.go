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

// RoutingConfig maps harness roles to specific providers and models.
type RoutingConfig struct {
	ChatProvider      string `json:"chat_provider"`
	ChatModel         string `json:"chat_model"`
	FastProvider      string `json:"fast_provider"`
	FastModel         string `json:"fast_model"`
	BuilderProvider   string `json:"builder_provider"`
	BuilderModel      string `json:"builder_model"`
	EmbeddingProvider string `json:"embedding_provider"`
	EmbeddingModel    string `json:"embedding_model"`
}

// RuntimeSettings is persisted in PostgreSQL settings table and editable via the Settings UI.
type RuntimeSettings struct {
	Providers           []ProviderConfig `json:"providers"`
	Routing             RoutingConfig    `json:"routing"`
	ContextBudgetTokens int              `json:"context_budget_tokens"`
	AutoProposeApps     bool             `json:"auto_propose_apps"`
	DeveloperMode       bool             `json:"developer_mode"`
	RequireMCPApproval  bool             `json:"require_mcp_approval"`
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
		},
		ContextBudgetTokens: 64000,
		AutoProposeApps:     true,
		DeveloperMode:       false,
		RequireMCPApproval:  true,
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
