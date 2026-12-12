package llm

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/config"
)

type topicCtxKey struct{}

// WithTopicID attaches a Topic ID to ctx so the LLM Router can attribute token usage to that topic.
func WithTopicID(ctx context.Context, topicID uuid.UUID) context.Context {
	return context.WithValue(ctx, topicCtxKey{}, topicID)
}

func topicIDFromCtx(ctx context.Context) *uuid.UUID {
	if v, ok := ctx.Value(topicCtxKey{}).(uuid.UUID); ok && v != uuid.Nil {
		return &v
	}
	return nil
}

// UsageEvent captures token usage and cost for one LLM call.
type UsageEvent struct {
	TopicID          *uuid.UUID
	Provider         string
	Model            string
	Role             string
	PromptTokens     int64
	CompletionTokens int64
	EstCostUSD       float64
	LatencyMs        int64
}

// Router resolves role-based model requests to live configured LLM providers.
type Router struct {
	mu        sync.RWMutex
	settings  config.RuntimeSettings
	usageHook func(UsageEvent)
}

func NewRouter(settings config.RuntimeSettings) *Router {
	return &Router{settings: settings}
}

// SetUsageHook registers a callback invoked after every LLM generation for cost & token telemetry.
func (r *Router) SetUsageHook(fn func(UsageEvent)) {
	r.mu.Lock()
	r.usageHook = fn
	r.mu.Unlock()
}

func (r *Router) UpdateSettings(settings config.RuntimeSettings) {
	r.mu.Lock()
	r.settings = settings
	r.mu.Unlock()
}

func (r *Router) Settings() config.RuntimeSettings {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.settings
}

// Resolve returns the concrete Provider and model name for a given harness role.
func (r *Router) Resolve(role Role) (Provider, string, error) {
	r.mu.RLock()
	s := r.settings
	r.mu.RUnlock()

	var providerID, model string
	switch role {
	case RoleFast:
		providerID, model = s.Routing.FastProvider, s.Routing.FastModel
	case RoleBuilder:
		providerID, model = s.Routing.BuilderProvider, s.Routing.BuilderModel
	case RoleEmbedding:
		providerID, model = s.Routing.EmbeddingProvider, s.Routing.EmbeddingModel
	default:
		providerID, model = s.Routing.ChatProvider, s.Routing.ChatModel
	}

	// Fallback to chat provider if fast/builder not set
	if providerID == "" && role != RoleEmbedding {
		providerID, model = s.Routing.ChatProvider, s.Routing.ChatModel
	}
	if providerID == "" {
		return nil, "", fmt.Errorf("no provider configured for role %q — open Settings to add an API key", role)
	}

	pc, ok := s.FindProvider(providerID)
	if !ok {
		return nil, "", fmt.Errorf("provider %q not found in settings", providerID)
	}
	if !pc.Enabled {
		return nil, "", fmt.Errorf("provider %q is disabled in settings", providerID)
	}
	if model == "" {
		model = pc.DefaultModel
	}
	prov, err := BuildProvider(pc)
	if err != nil {
		return nil, "", err
	}
	return prov, model, nil
}

// Generate routes a request using the specified harness role and emits usage telemetry.
func (r *Router) Generate(ctx context.Context, role Role, req Request, onStream func(StreamEvent)) (*Response, error) {
	prov, model, err := r.Resolve(role)
	if err != nil {
		return nil, err
	}
	if req.Model == "" {
		req.Model = model
	}
	start := time.Now()
	resp, err := prov.Generate(ctx, req, onStream)
	if err == nil && resp != nil {
		r.mu.RLock()
		hook := r.usageHook
		r.mu.RUnlock()
		if hook != nil {
			hook(UsageEvent{
				TopicID:          topicIDFromCtx(ctx),
				Provider:         prov.ID(),
				Model:            req.Model,
				Role:             string(role),
				PromptTokens:     resp.PromptTokens,
				CompletionTokens: resp.CompletionTokens,
				EstCostUSD:       EstimateCostUSD(req.Model, resp.PromptTokens, resp.CompletionTokens),
				LatencyMs:        time.Since(start).Milliseconds(),
			})
		}
	}
	return resp, err
}

// EstimateCostUSD calculates an approximate USD cost per 1M input/output tokens for mainstream models.
func EstimateCostUSD(model string, promptTok, compTok int64) float64 {
	m := strings.ToLower(model)
	var inPerM, outPerM float64
	switch {
	case strings.Contains(m, "opus"):
		inPerM, outPerM = 15.0, 75.0
	case strings.Contains(m, "sonnet"):
		inPerM, outPerM = 3.0, 15.0
	case strings.Contains(m, "haiku"):
		inPerM, outPerM = 0.8, 4.0
	case strings.Contains(m, "gpt-4.1-mini") || strings.Contains(m, "gpt-4o-mini"):
		inPerM, outPerM = 0.4, 1.6
	case strings.Contains(m, "gpt-4"):
		inPerM, outPerM = 2.0, 8.0
	case strings.Contains(m, "gemini-2.5-pro") || strings.Contains(m, "gemini-3"):
		inPerM, outPerM = 1.25, 10.0
	case strings.Contains(m, "gemini"):
		inPerM, outPerM = 0.15, 0.60
	case strings.Contains(m, "ollama") || strings.Contains(m, "qwen") || strings.Contains(m, "llama"):
		inPerM, outPerM = 0.0, 0.0
	default:
		inPerM, outPerM = 1.0, 4.0
	}
	return (float64(promptTok)*inPerM + float64(compTok)*outPerM) / 1_000_000.0
}

// Embed computes embeddings if an embedding provider is configured (returns nil, nil if unconfigured).
func (r *Router) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	prov, model, err := r.Resolve(RoleEmbedding)
	if err != nil || model == "" {
		return nil, nil
	}
	return prov.Embed(ctx, model, texts)
}

// BuildProvider instantiates a provider adapter from config.
func BuildProvider(pc config.ProviderConfig) (Provider, error) {
	switch pc.Kind {
	case "openai":
		if pc.APIKey == "" {
			return nil, fmt.Errorf("provider %q requires an API key", pc.Name)
		}
		return NewOpenAIProvider(pc.ID, pc.APIKey, pc.BaseURL), nil
	case "openai_compat":
		key := pc.APIKey
		if key == "" {
			key = "local"
		}
		return NewOpenAIProvider(pc.ID, key, pc.BaseURL), nil
	case "anthropic":
		if pc.APIKey == "" {
			return nil, fmt.Errorf("provider %q requires an API key", pc.Name)
		}
		return NewAnthropicProvider(pc.ID, pc.APIKey, pc.BaseURL), nil
	case "gemini":
		if pc.APIKey == "" {
			return nil, fmt.Errorf("provider %q requires an API key", pc.Name)
		}
		return NewGeminiProvider(pc.ID, pc.APIKey), nil
	default:
		return nil, fmt.Errorf("unsupported provider kind %q", pc.Kind)
	}
}
