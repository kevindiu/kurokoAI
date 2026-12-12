package llm

import (
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTopicIDContext(t *testing.T) {
	if got := topicIDFromCtx(context.Background()); got != nil {
		t.Fatalf("expected nil topic ID from empty ctx, got %v", got)
	}
	if got := topicIDFromCtx(WithTopicID(context.Background(), uuid.Nil)); got != nil {
		t.Fatalf("expected nil topic ID when uuid.Nil stored, got %v", got)
	}
	id := uuid.New()
	got := topicIDFromCtx(WithTopicID(context.Background(), id))
	if got == nil || *got != id {
		t.Fatalf("expected %s, got %v", id, got)
	}
}

func TestEstimateCostUSD(t *testing.T) {
	cases := []struct {
		model     string
		promptTok int64
		compTok   int64
		want      float64
	}{
		{"claude-opus-4-1", 1_000_000, 1_000_000, 90.0},
		{"claude-sonnet-4-6", 1_000_000, 1_000_000, 18.0},
		{"claude-3-5-haiku", 1_000_000, 1_000_000, 4.8},
		{"gpt-4.1-mini", 1_000_000, 1_000_000, 2.0},
		{"gpt-4o-mini", 500_000, 500_000, 1.0},
		{"gpt-4.1", 1_000_000, 1_000_000, 10.0},
		{"gemini-2.5-pro", 1_000_000, 1_000_000, 11.25},
		{"gemini-2.5-flash", 1_000_000, 1_000_000, 0.75},
		{"qwen2.5-coder:14b", 1_000_000, 1_000_000, 0.0},
		{"llama3.3", 1_000_000, 1_000_000, 0.0},
		{"custom-unknown-model", 1_000_000, 1_000_000, 5.0},
	}
	for _, tc := range cases {
		got := EstimateCostUSD(tc.model, tc.promptTok, tc.compTok)
		if math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("EstimateCostUSD(%q) = %v, want %v", tc.model, got, tc.want)
		}
	}
}

func TestBuildProvider(t *testing.T) {
	if _, err := BuildProvider(config.ProviderConfig{ID: "openai", Name: "OpenAI", Kind: "openai"}); err == nil {
		t.Fatal("expected error for openai without API key")
	}
	if _, err := BuildProvider(config.ProviderConfig{ID: "anthropic", Name: "Anthropic", Kind: "anthropic"}); err == nil {
		t.Fatal("expected error for anthropic without API key")
	}
	if _, err := BuildProvider(config.ProviderConfig{ID: "gemini", Name: "Gemini", Kind: "gemini"}); err == nil {
		t.Fatal("expected error for gemini without API key")
	}
	if _, err := BuildProvider(config.ProviderConfig{ID: "x", Kind: "invalid"}); err == nil {
		t.Fatal("expected error for unsupported provider kind")
	}

	p, err := BuildProvider(config.ProviderConfig{ID: "ollama", Kind: "openai_compat", BaseURL: "http://localhost:11434/v1"})
	if err != nil || p.ID() != "ollama" {
		t.Fatalf("expected openai_compat without key to succeed, got p=%v err=%v", p, err)
	}
	p2, err := BuildProvider(config.ProviderConfig{ID: "openai", Kind: "openai", APIKey: "sk-test"})
	if err != nil || p2.ID() != "openai" {
		t.Fatalf("expected openai with key to succeed, got p=%v err=%v", p2, err)
	}
	p3, err := BuildProvider(config.ProviderConfig{ID: "anthropic", Kind: "anthropic", APIKey: "sk-ant-test"})
	if err != nil || p3.ID() != "anthropic" {
		t.Fatalf("expected anthropic with key to succeed, got p=%v err=%v", p3, err)
	}
	p4, err := BuildProvider(config.ProviderConfig{ID: "gemini", Kind: "gemini", APIKey: "AIza-test"})
	if err != nil || p4.ID() != "gemini" {
		t.Fatalf("expected gemini with key to succeed, got p=%v err=%v", p4, err)
	}
}

func TestRouterResolveAndFallback(t *testing.T) {
	settings := config.RuntimeSettings{
		Providers: []config.ProviderConfig{
			{ID: "openai", Name: "OpenAI", Kind: "openai", APIKey: "sk-1", DefaultModel: "gpt-4.1", Enabled: true},
			{ID: "disabled", Name: "Disabled", Kind: "openai", APIKey: "sk-2", DefaultModel: "gpt-4.1", Enabled: false},
		},
		Routing: config.RoutingConfig{
			ChatProvider: "openai",
			ChatModel:    "", // should fall back to provider DefaultModel
			FastProvider: "", // should fall back to ChatProvider
		},
	}

	r := NewRouter(settings)

	// 1. Chat resolves to default model
	prov, model, err := r.Resolve(RoleChat)
	if err != nil || prov.ID() != "openai" || model != "gpt-4.1" {
		t.Fatalf("RoleChat resolve: prov=%v model=%q err=%v", prov, model, err)
	}

	// 2. Fast falls back to chat provider when unset
	prov, model, err = r.Resolve(RoleFast)
	if err != nil || prov.ID() != "openai" || model != "gpt-4.1" {
		t.Fatalf("RoleFast fallback resolve: prov=%v model=%q err=%v", prov, model, err)
	}

	// 3. Embedding does NOT fall back to chat provider
	if _, _, err := r.Resolve(RoleEmbedding); err == nil {
		t.Fatal("expected RoleEmbedding to fail when unconfigured")
	}
	if vecs, err := r.Embed(context.Background(), []string{"hello"}); err != nil || vecs != nil {
		t.Fatalf("expected unconfigured Embed to return nil, nil; got vecs=%v err=%v", vecs, err)
	}

	// 4. Disabled provider returns error after live UpdateSettings
	settings.Routing.BuilderProvider = "disabled"
	r.UpdateSettings(settings)
	if _, _, err := r.Resolve(RoleBuilder); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled provider error, got %v", err)
	}
}

func TestRouterGenerate_EmitsUsageHook(t *testing.T) {
	origTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = origTransport })

	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"id":"chatcmpl-1","object":"chat.completion","created":1700000000,"model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"Hello from mock LLM!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":500,"total_tokens":1500}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})

	r := NewRouter(config.RuntimeSettings{
		Providers: []config.ProviderConfig{
			{ID: "mock", Name: "Mock", Kind: "openai_compat", BaseURL: "http://mock.invalid/v1", DefaultModel: "gpt-4o-mini", Enabled: true},
		},
		Routing: config.RoutingConfig{ChatProvider: "mock", ChatModel: "gpt-4o-mini"},
	})

	var captured *UsageEvent
	r.SetUsageHook(func(ev UsageEvent) {
		evCopy := ev
		captured = &evCopy
	})

	tid := uuid.New()
	resp, err := r.Generate(WithTopicID(context.Background(), tid), RoleChat, Request{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if resp.Text != "Hello from mock LLM!" {
		t.Fatalf("unexpected text: %q", resp.Text)
	}
	if captured == nil {
		t.Fatal("expected usage hook to be called")
	}
	if captured.TopicID == nil || *captured.TopicID != tid {
		t.Fatalf("expected topic ID %s, got %v", tid, captured.TopicID)
	}
	if captured.PromptTokens != 1000 || captured.CompletionTokens != 500 {
		t.Fatalf("unexpected token counts: %+v", captured)
	}
	if captured.EstCostUSD <= 0 {
		t.Fatalf("expected positive EstCostUSD for gpt-4o-mini, got %v", captured.EstCostUSD)
	}
}
