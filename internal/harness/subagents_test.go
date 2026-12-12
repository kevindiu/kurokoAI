package harness

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/llm"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestParseSlashCommand(t *testing.T) {
	slug, rest, ok := ParseSlashCommand("/research best ramen in Shinjuku")
	if !ok || slug != "research" || rest != "best ramen in Shinjuku" {
		t.Fatalf("got slug=%q rest=%q ok=%v", slug, rest, ok)
	}
	slug2, rest2, ok2 := ParseSlashCommand("/summarize")
	if !ok2 || slug2 != "summarize" || rest2 != "" {
		t.Fatalf("got slug=%q rest=%q ok=%v", slug2, rest2, ok2)
	}
	if _, _, ok := ParseSlashCommand("/apps/budget/items"); ok {
		t.Fatal("expected /apps/ path not to be parsed as a slash skill")
	}
	if _, _, ok := ParseSlashCommand("hello world"); ok {
		t.Fatal("expected normal sentence not to be parsed as a slash skill")
	}
}

func TestExpandSkillPrompt(t *testing.T) {
	sk := &db.Skill{
		Slug:           "research",
		PromptTemplate: "Investigate {{input}} thoroughly.",
	}
	if got := ExpandSkillPrompt(sk, "Tokyo hotels"); got != "Investigate Tokyo hotels thoroughly." {
		t.Fatalf("ExpandSkillPrompt = %q", got)
	}
	skNoPlaceholder := &db.Skill{
		Slug:           "brief",
		PromptTemplate: "Give me today's brief.",
	}
	if got := ExpandSkillPrompt(skNoPlaceholder, "focus on budget"); got != "Give me today's brief.\n\nfocus on budget" {
		t.Fatalf("ExpandSkillPrompt without placeholder = %q", got)
	}
}

func TestRunParallelSubAgents_ConcurrencyAndCap(t *testing.T) {
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })

	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		reply := "Sub-agent findings ready."
		payload, _ := json.Marshal(map[string]any{
			"id":      "sub-1",
			"object":  "chat.completion",
			"created": 1700000000,
			"model":   "gpt-4o-mini",
			"choices": []map[string]any{{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": reply},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 20, "completion_tokens": 10},
		})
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
	settings.Harness.MaxSubAgents = 2
	settings.Harness.SubAgentMaxSteps = 3

	h := &Harness{llmRouter: llm.NewRouter(settings)}

	var mu sync.Mutex
	var events []AGUIEvent
	emit := func(ev AGUIEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}

	// Pass 3 tasks, verify MaxSubAgents=2 caps concurrent execution cleanly
	results := h.runParallelSubAgents(context.Background(), &db.Topic{Slug: "demo"}, []SubAgentTask{
		{Role: "Price Checker", Prompt: "Check flight prices"},
		{Role: "Hotel Reviewer", Prompt: "Check hotel reviews"},
		{Role: "Extra Task", Prompt: "Should be capped by MaxSubAgents=2"},
	}, emit)

	if len(results) != 2 {
		t.Fatalf("expected results capped to MaxSubAgents=2, got %d", len(results))
	}
	for _, r := range results {
		if r.Error != "" || r.Output != "Sub-agent findings ready." || r.Steps != 1 {
			t.Fatalf("unexpected subagent result: %+v", r)
		}
	}
	starts, ends := 0, 0
	for _, ev := range events {
		if ev.Type == "subagent_start" {
			starts++
		} else if ev.Type == "subagent_end" {
			ends++
		}
	}
	if starts != 2 || ends != 2 {
		t.Fatalf("expected 2 start and 2 end events, got starts=%d ends=%d", starts, ends)
	}
}
