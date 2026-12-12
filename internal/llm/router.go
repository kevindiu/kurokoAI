package llm

import (
	"context"
	"fmt"
	"sync"

	"github.com/kevindiu/kurokoAI/internal/config"
)

// Router resolves role-based model requests to live configured LLM providers.
type Router struct {
	mu       sync.RWMutex
	settings config.RuntimeSettings
}

func NewRouter(settings config.RuntimeSettings) *Router {
	return &Router{settings: settings}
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

// Generate routes a request using the specified harness role.
func (r *Router) Generate(ctx context.Context, role Role, req Request, onStream func(StreamEvent)) (*Response, error) {
	prov, model, err := r.Resolve(role)
	if err != nil {
		return nil, err
	}
	if req.Model == "" {
		req.Model = model
	}
	return prov.Generate(ctx, req, onStream)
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
