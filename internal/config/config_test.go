package config

import (
	"testing"
	"time"
)

func TestMaskSecret(t *testing.T) {
	if got := MaskSecret("sk-proj-1234567890abcdef"); got != "sk-p••••••••cdef" {
		t.Fatalf("unexpected masked secret: %q", got)
	}
	if got := MaskSecret("short"); got != "••••••••" {
		t.Fatalf("expected short secret fully masked, got: %q", got)
	}
	if got := MaskSecret("ollama"); got != "ollama" {
		t.Fatalf("expected ollama placeholder unchanged, got: %q", got)
	}
	if got := MaskSecret(""); got != "" {
		t.Fatalf("expected empty unchanged, got: %q", got)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("PORT", "9091")
	t.Setenv("DATA_DIR", tmp)
	t.Setenv("SOCKET_DIR", tmp+"/socks")
	t.Setenv("APP_IDLE_TIMEOUT_MINUTES", "25")
	t.Setenv("KUROKO_OFFLINE_BUILD", "false")
	t.Setenv("APP_MEM_LIMIT", "512MiB")
	t.Setenv("OPENAI_API_KEY", "sk-test-env")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != "9091" || cfg.AppIdleTimeout != 25*time.Minute || cfg.OfflineBuild || cfg.AppMemLimit != "512MiB" {
		t.Fatalf("unexpected loaded config: %+v", cfg)
	}
	if cfg.OpenAIKey != "sk-test-env" {
		t.Fatalf("expected OpenAIKey from env, got %q", cfg.OpenAIKey)
	}
}

func TestDefaultRuntimeSettingsAndFindProvider(t *testing.T) {
	cfg := &Config{
		OpenAIKey:     "sk-openai-123456789",
		AnthropicKey:  "sk-ant-123456789",
		OllamaBaseURL: "http://localhost:11434/v1",
		OfflineBuild:  true,
		AppMemLimit:   "128MiB",
	}
	s := DefaultRuntimeSettings(cfg)
	if s.Routing.ChatProvider == "" || s.Routing.BuilderProvider == "" {
		t.Fatalf("expected routing defaults populated when keys present: %+v", s.Routing)
	}
	p, ok := s.FindProvider("openai")
	if !ok || !p.Enabled || p.APIKey != "sk-openai-123456789" {
		t.Fatalf("expected enabled openai provider, got %+v ok=%v", p, ok)
	}
	if _, ok := s.FindProvider("nonexistent"); ok {
		t.Fatal("expected nonexistent provider to return false")
	}

	masked := s.Masked()
	mp, _ := masked.FindProvider("openai")
	if mp.APIKey == "sk-openai-123456789" || mp.APIKey == "" {
		t.Fatalf("expected masked API key, got %q", mp.APIKey)
	}
}

func TestRuntimeSettingsNormalize(t *testing.T) {
	var s RuntimeSettings
	s.Normalize(&Config{OfflineBuild: true, AppMemLimit: "256MiB"})
	if s.Harness.MaxToolSteps != 8 || s.Harness.CompactionTriggerRatio != 0.75 {
		t.Fatalf("unexpected harness defaults: %+v", s.Harness)
	}
	if s.Topic.CandidateTopicLimit != 10 || s.Topic.DriftConfidenceThreshold != 0.78 {
		t.Fatalf("unexpected topic defaults: %+v", s.Topic)
	}
	if s.Builder.MaxBuildAttempts != 4 || len(s.Builder.ForbiddenImports) == 0 {
		t.Fatalf("unexpected builder defaults: %+v", s.Builder)
	}
	if s.Runtime.AppMemLimit != "256MiB" || s.Runtime.CircuitBreakerThreshold != 3 || s.Runtime.AIRPCRateLimitPerMin != 20 {
		t.Fatalf("unexpected runtime defaults: %+v", s.Runtime)
	}

	// Verify extreme out-of-range values are clamped safely
	s.Harness.MaxToolSteps = 999
	s.Harness.CompactionTriggerRatio = 5.0
	s.Builder.MaxBuildAttempts = 50
	s.Runtime.AppPGMaxConns = 500
	s.Runtime.SQLMaxRows = 99999
	s.Normalize(&Config{AppMemLimit: "128MiB"})
	if s.Harness.MaxToolSteps > 32 {
		t.Fatalf("expected MaxToolSteps clamped <=32, got %d", s.Harness.MaxToolSteps)
	}
	if s.Harness.CompactionTriggerRatio > 0.95 {
		t.Fatalf("expected CompactionTriggerRatio clamped <=0.95, got %v", s.Harness.CompactionTriggerRatio)
	}
	if s.Builder.MaxBuildAttempts > 10 {
		t.Fatalf("expected MaxBuildAttempts clamped <=10, got %d", s.Builder.MaxBuildAttempts)
	}
	if s.Runtime.AppPGMaxConns > 32 {
		t.Fatalf("expected AppPGMaxConns clamped <=32, got %d", s.Runtime.AppPGMaxConns)
	}
	if s.Runtime.SQLMaxRows > 2000 {
		t.Fatalf("expected SQLMaxRows clamped <=2000, got %d", s.Runtime.SQLMaxRows)
	}
}
