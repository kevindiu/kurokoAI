package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

// Router resolves role-based model requests to live configured LLM providers,
// with automatic retry-with-backoff, fallback chains, prompt caching, and thinking extraction.
type Router struct {
	mu             sync.RWMutex
	settings       config.RuntimeSettings
	usageHook      func(UsageEvent)
	retryBaseDelay time.Duration
}

func NewRouter(settings config.RuntimeSettings) *Router {
	return &Router{
		settings:       settings,
		retryBaseDelay: 250 * time.Millisecond,
	}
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

type resolvedCandidate struct {
	provider Provider
	model    string
}

func (r *Router) resolveCandidates(role Role) ([]resolvedCandidate, error) {
	prov, model, err := r.Resolve(role)
	r.mu.RLock()
	s := r.settings
	r.mu.RUnlock()

	var out []resolvedCandidate
	seen := map[string]bool{}
	if err == nil {
		out = append(out, resolvedCandidate{provider: prov, model: model})
		seen[prov.ID()+":"+model] = true
	}

	if role != RoleEmbedding {
		for _, fb := range s.Routing.Fallbacks {
			if strings.TrimSpace(fb.Provider) == "" {
				continue
			}
			pc, ok := s.FindProvider(fb.Provider)
			if !ok || !pc.Enabled {
				continue
			}
			m := strings.TrimSpace(fb.Model)
			if m == "" {
				m = pc.DefaultModel
			}
			key := pc.ID + ":" + m
			if seen[key] {
				continue
			}
			p, buildErr := BuildProvider(pc)
			if buildErr != nil {
				continue
			}
			seen[key] = true
			out = append(out, resolvedCandidate{provider: p, model: m})
		}
	}

	if len(out) == 0 {
		return nil, err
	}
	return out, nil
}

// Generate routes a request using the specified harness role with exponential backoff retries,
// multi-provider fallback chain, prompt caching, <think> reasoning separation, and usage telemetry.
func (r *Router) Generate(ctx context.Context, role Role, req Request, onStream func(StreamEvent)) (*Response, error) {
	candidates, err := r.resolveCandidates(role)
	if err != nil {
		return nil, err
	}

	r.mu.RLock()
	retries := r.settings.Routing.RetryAttempts
	enableCache := r.settings.Routing.EnablePromptCache
	baseDelay := r.retryBaseDelay
	hook := r.usageHook
	r.mu.RUnlock()
	if retries < 0 {
		retries = 0
	}
	if baseDelay <= 0 {
		baseDelay = 250 * time.Millisecond
	}
	req.EnableCache = enableCache

	var lastErr error
	for ci, cand := range candidates {
		attemptReq := req
		if ci == 0 && attemptReq.Model != "" {
			// preserve explicit caller model override on primary candidate
		} else {
			attemptReq.Model = cand.model
		}

		for attempt := 0; attempt <= retries; attempt++ {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			start := time.Now()
			emittedAny := false
			var splitter ThinkSplitter

			var wrappedStream func(StreamEvent)
			if onStream != nil {
				wrappedStream = func(ev StreamEvent) {
					if ev.ReasoningDelta != "" {
						emittedAny = true
						onStream(StreamEvent{ReasoningDelta: ev.ReasoningDelta})
					}
					if ev.TextDelta != "" {
						txt, think := splitter.Feed(ev.TextDelta)
						if think != "" {
							emittedAny = true
							onStream(StreamEvent{ReasoningDelta: think})
						}
						if txt != "" {
							emittedAny = true
							onStream(StreamEvent{TextDelta: txt})
						}
					}
					if ev.Done {
						txt, think := splitter.Flush()
						if think != "" {
							onStream(StreamEvent{ReasoningDelta: think})
						}
						if txt != "" {
							onStream(StreamEvent{TextDelta: txt})
						}
						onStream(StreamEvent{Done: true})
					}
				}
			}

			resp, genErr := cand.provider.Generate(ctx, attemptReq, wrappedStream)
			if genErr == nil && resp != nil {
				// Separate inline <think>...</think> blocks if present in final response text
				if strings.Contains(resp.Text, thinkOpenTag) {
					extraThink, cleanText := SplitThinkTags(resp.Text)
					resp.Text = cleanText
					if extraThink != "" {
						if resp.Reasoning != "" {
							resp.Reasoning += "\n" + extraThink
						} else {
							resp.Reasoning = extraThink
						}
					}
				}
				if hook != nil {
					hook(UsageEvent{
						TopicID:          topicIDFromCtx(ctx),
						Provider:         cand.provider.ID(),
						Model:            attemptReq.Model,
						Role:             string(role),
						PromptTokens:     resp.PromptTokens,
						CompletionTokens: resp.CompletionTokens,
						EstCostUSD:       EstimateCostUSD(attemptReq.Model, resp.PromptTokens, resp.CompletionTokens),
						LatencyMs:        time.Since(start).Milliseconds(),
					})
				}
				return resp, nil
			}

			lastErr = genErr
			if ctx.Err() != nil || emittedAny {
				return nil, lastErr
			}

			if attempt < retries && isRetryableError(genErr) {
				delay := baseDelay * time.Duration(1<<attempt)
				slog.Warn("retrying transient LLM error", "provider", cand.provider.ID(), "model", attemptReq.Model, "attempt", attempt+1, "delay", delay, "err", genErr)
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(delay):
				}
				continue
			}
			break
		}

		if ci+1 < len(candidates) && ctx.Err() == nil {
			slog.Warn("primary LLM failed; falling back to backup route",
				"failed_provider", cand.provider.ID(),
				"failed_model", attemptReq.Model,
				"next_provider", candidates[ci+1].provider.ID(),
				"next_model", candidates[ci+1].model,
				"err", lastErr,
			)
		}
	}

	return nil, lastErr
}

func isRetryableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"429", "rate limit", "too many requests",
		"500", "502", "503", "504",
		"overloaded", "temporarily unavailable", "timeout", "connection reset", "eof",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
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
