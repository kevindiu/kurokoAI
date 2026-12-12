package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/llm"
)

func TestOffloadIfLarge(t *testing.T) {
	tmp := t.TempDir()
	settings := config.DefaultRuntimeSettings(&config.Config{})
	settings.Harness.ToolOutputOffloadBytes = 64

	h := &Harness{
		cfg:       &config.Config{DataDir: tmp},
		llmRouter: llm.NewRouter(settings),
	}
	tid := uuid.New()

	// Small output stays inline
	small := "short tool output"
	if got := h.offloadIfLarge(tid, "web_fetch", small); got != small {
		t.Fatalf("expected small output unchanged, got %q", got)
	}

	// Oversized output gets truncated and full content written to scratch file
	big := strings.Repeat("A", 200)
	got := h.offloadIfLarge(tid, "web_fetch", big)
	if !strings.HasPrefix(got, strings.Repeat("A", 64)) {
		t.Fatalf("expected truncated prefix, got %q", got)
	}
	if !strings.Contains(got, "full output saved at ") {
		t.Fatalf("expected offload notice, got %q", got)
	}
	idx := strings.Index(got, "full output saved at ")
	path := strings.TrimSuffix(got[idx+len("full output saved at "):], "]")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected offloaded scratch file at %q: %v", path, err)
	}
	if string(saved) != big {
		t.Fatalf("saved scratch content mismatch: len=%d want=%d", len(saved), len(big))
	}
}

func TestTruncatePreview(t *testing.T) {
	if got := truncatePreview("hello", 10); got != "hello" {
		t.Fatalf("expected unchanged string, got %q", got)
	}
	if got := truncatePreview("abcdefghij", 5); got != "abcde..." {
		t.Fatalf("expected truncated string, got %q", got)
	}
}
