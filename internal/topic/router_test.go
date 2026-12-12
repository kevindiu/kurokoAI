package topic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/llm"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockLLMJSONResponse(t *testing.T, content string) *llm.Router {
	t.Helper()
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })

	payload, _ := json.Marshal(map[string]any{
		"id":      "chatcmpl-test",
		"object":  "chat.completion",
		"created": 1700000000,
		"model":   "gpt-4o-mini",
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": content},
			"finish_reason": "stop",
		}},
		"usage": map[string]any{"prompt_tokens": 50, "completion_tokens": 30, "total_tokens": 80},
	})
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(string(payload))),
			Request:    req,
		}, nil
	})

	settings := config.DefaultRuntimeSettings(&config.Config{})
	settings.Providers = []config.ProviderConfig{
		{ID: "mock", Name: "Mock", Kind: "openai_compat", BaseURL: "http://mock.invalid/v1", DefaultModel: "gpt-4o-mini", Enabled: true},
	}
	settings.Routing.FastProvider = "mock"
	settings.Routing.FastModel = "gpt-4o-mini"
	return llm.NewRouter(settings)
}

func TestExtractJSON(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"```json\n{\"action\":\"create\"}\n```", `{"action":"create"}`},
		{"Sure! Here is the JSON:\n{\"a\":1,\"b\":{\"c\":2}}\nThanks!", `{"a":1,"b":{"c":2}}`},
		{"  {\"drifted\":false}  ", `{"drifted":false}`},
		{"no braces here", "no braces here"},
	}
	for _, tc := range cases {
		if got := extractJSON(tc.in); got != tc.want {
			t.Errorf("extractJSON(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFallbackTitle(t *testing.T) {
	if got := fallbackTitle("   \n\t "); got != "New Topic" {
		t.Fatalf("expected 'New Topic' for blank input, got %q", got)
	}
	if got := fallbackTitle("Tokyo Trip\nItinerary"); got != "Tokyo Trip Itinerary" {
		t.Fatalf("expected newline replaced with space, got %q", got)
	}
	// Multi-byte UTF-8 (Cantonese) truncation should slice by rune, never corrupt UTF-8
	longCJK := strings.Repeat("旅行預算管理", 10) // 60 runes
	got := fallbackTitle(longCJK)
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("expected ellipsis suffix for long title, got %q", got)
	}
	if len([]rune(got)) != 39 {
		t.Fatalf("expected 36 runes + 3 dots = 39 runes, got %d (%q)", len([]rune(got)), got)
	}
}

func TestClassifyWithLLM(t *testing.T) {
	llmRouter := mockLLMJSONResponse(t, "```json\n{\"action\":\"create\",\"title\":\"Tokyo Trip\",\"slug\":\"tokyo-trip\",\"icon\":\"🗼\",\"summary\":\"Plan a 5-day Tokyo trip\",\"confidence\":0.95,\"reason\":\"new travel topic\"}\n```")
	router := NewRouter(nil, llmRouter)

	dec, err := router.classifyWithLLM(context.Background(), "Help me plan a 5-day trip to Tokyo", nil)
	if err != nil {
		t.Fatalf("classifyWithLLM failed: %v", err)
	}
	if dec.Action != "create" || dec.Slug != "tokyo-trip" || dec.Icon != "🗼" || dec.Confidence != 0.95 {
		t.Fatalf("unexpected classifier decision: %+v", dec)
	}
}

func TestDetectDrift(t *testing.T) {
	cur := &db.Topic{Title: "Monthly Budget", Summary: "Track monthly expenses", AppStatus: "ready"}

	// 1. Short message or nil topic skips LLM call cleanly
	emptyRouter := NewRouter(nil, llm.NewRouter(config.RuntimeSettings{}))
	if sug, err := emptyRouter.DetectDrift(context.Background(), nil, "something completely unrelated"); err != nil || sug != nil {
		t.Fatalf("expected nil for nil topic, got sug=%v err=%v", sug, err)
	}
	if sug, err := emptyRouter.DetectDrift(context.Background(), cur, "ok thx"); err != nil || sug != nil {
		t.Fatalf("expected nil for short message, got sug=%v err=%v", sug, err)
	}

	// 2. High-confidence drift returns suggestion with sanitized slug
	llmRouter := mockLLMJSONResponse(t, `{"drifted":true,"confidence":0.92,"suggested_title":"Marathon Training","suggested_slug":"Marathon Training!!","suggested_icon":"🏃","summary":"16-week marathon plan","reason":"unrelated fitness topic"}`)
	r := NewRouter(nil, llmRouter)
	sug, err := r.DetectDrift(context.Background(), cur, "Can you build a 16-week marathon training schedule for me?")
	if err != nil {
		t.Fatalf("DetectDrift failed: %v", err)
	}
	if sug == nil || !sug.Drifted || sug.SuggestedSlug != "marathon-training" {
		t.Fatalf("unexpected drift suggestion: %+v", sug)
	}

	// 3. Confidence below threshold returns nil
	llmLow := mockLLMJSONResponse(t, `{"drifted":true,"confidence":0.50,"suggested_title":"Other","suggested_slug":"other","suggested_icon":"✨"}`)
	rLow := NewRouter(nil, llmLow)
	if sug, err := rLow.DetectDrift(context.Background(), cur, "Maybe look into ETFs as well as budget?"); err != nil || sug != nil {
		t.Fatalf("expected nil when below confidence threshold, got sug=%v err=%v", sug, err)
	}

	// 4. Disabled drift detection returns nil even for high confidence
	s := llmRouter.Settings()
	s.Topic.DriftDetectionEnabled = false
	llmRouter.UpdateSettings(s)
	if sug, err := r.DetectDrift(context.Background(), cur, "Let's plan a completely separate Japan ski trip"); err != nil || sug != nil {
		t.Fatalf("expected nil when drift detection disabled, got sug=%v err=%v", sug, err)
	}
}
