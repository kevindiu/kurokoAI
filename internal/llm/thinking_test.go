package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kevindiu/kurokoAI/internal/config"
)

func TestThinkSplitter_ChunkedStreaming(t *testing.T) {
	chunks := []string{
		"Intro ",
		"<th",
		"ink>step 1: check ",
		"budget</th",
		"ink>Final answer!",
	}
	var ts ThinkSplitter
	var textOut, thinkOut strings.Builder
	for _, ch := range chunks {
		tx, th := ts.Feed(ch)
		textOut.WriteString(tx)
		thinkOut.WriteString(th)
	}
	tx, th := ts.Flush()
	textOut.WriteString(tx)
	thinkOut.WriteString(th)

	if thinkOut.String() != "step 1: check budget" {
		t.Fatalf("unexpected thinking: %q", thinkOut.String())
	}
	if textOut.String() != "Intro Final answer!" {
		t.Fatalf("unexpected visible text: %q", textOut.String())
	}
}

func TestSplitThinkTags(t *testing.T) {
	think, text := SplitThinkTags("<think>analyze tradeoffs</think>\nUse Postgres 18.")
	if think != "analyze tradeoffs" || text != "Use Postgres 18." {
		t.Fatalf("SplitThinkTags got think=%q text=%q", think, text)
	}
	think2, text2 := SplitThinkTags("Plain reply without tags")
	if think2 != "" || text2 != "Plain reply without tags" {
		t.Fatalf("unexpected plain SplitThinkTags: think=%q text=%q", think2, text2)
	}
}

func TestRouterGenerate_RetryThenSuccessAndFallbackChain(t *testing.T) {
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })

	// 1. Primary returns 429 once, then succeeds on retry with inline <think> tags
	var calls atomic.Int32
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		n := calls.Add(1)
		if n == 1 {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"429 rate limit exceeded"}}`)),
				Request:    req,
			}, nil
		}
		body := `{"id":"c1","object":"chat.completion","created":1700000000,"model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"<think>check 1+1</think>Answer is 2"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})

	r := NewRouter(config.RuntimeSettings{
		Providers: []config.ProviderConfig{
			{ID: "primary", Name: "Primary", Kind: "openai_compat", BaseURL: "http://primary.invalid/v1", DefaultModel: "gpt-4o-mini", Enabled: true},
			{ID: "backup", Name: "Backup", Kind: "openai_compat", BaseURL: "http://backup.invalid/v1", DefaultModel: "qwen3:14b", Enabled: true},
		},
		Routing: config.RoutingConfig{
			ChatProvider:      "primary",
			ChatModel:         "gpt-4o-mini",
			RetryAttempts:     2,
			EnablePromptCache: true,
			Fallbacks:         []config.FallbackRoute{{Provider: "backup", Model: "qwen3:14b"}},
		},
	})
	r.retryBaseDelay = time.Millisecond

	resp, err := r.Generate(context.Background(), RoleChat, Request{
		Messages: []Message{{Role: "user", Content: "1+1?"}},
	}, nil)
	if err != nil {
		t.Fatalf("expected retry to succeed, got err=%v", err)
	}
	if resp.Reasoning != "check 1+1" || resp.Text != "Answer is 2" {
		t.Fatalf("expected separated reasoning & text, got reasoning=%q text=%q", resp.Reasoning, resp.Text)
	}
	if calls.Load() < 2 {
		t.Fatalf("expected at least 2 HTTP calls due to retry, got %d", calls.Load())
	}

	// 2. Primary always fails with 503 -> router automatically falls back to backup provider
	var usedProvider string
	r.SetUsageHook(func(ev UsageEvent) { usedProvider = ev.Provider })
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "primary.invalid" {
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"503 overloaded"}}`)),
				Request:    req,
			}, nil
		}
		body := `{"id":"c2","object":"chat.completion","created":1700000000,"model":"qwen3:14b","choices":[{"index":0,"message":{"role":"assistant","content":"Served by backup!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":8}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})

	resp2, err := r.Generate(context.Background(), RoleChat, Request{
		Messages: []Message{{Role: "user", Content: "fallback test"}},
	}, nil)
	if err != nil {
		t.Fatalf("expected fallback route to succeed, got err=%v", err)
	}
	if resp2.Text != "Served by backup!" || usedProvider != "backup" {
		t.Fatalf("unexpected fallback result: text=%q provider=%q", resp2.Text, usedProvider)
	}

	// 3. Cancelled context aborts immediately without retrying or falling back
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Generate(ctx, RoleChat, Request{Messages: []Message{{Role: "user", Content: "stop"}}}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
