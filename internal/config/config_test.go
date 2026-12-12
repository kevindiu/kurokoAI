package config

import "testing"

func TestMaskSecret(t *testing.T) {
	if got := MaskSecret("sk-proj-1234567890abcdef"); got != "sk-p••••••••cdef" {
		t.Fatalf("unexpected masked secret: %q", got)
	}
	if got := MaskSecret("ollama"); got != "ollama" {
		t.Fatalf("expected ollama placeholder unchanged, got: %q", got)
	}
	if got := MaskSecret(""); got != "" {
		t.Fatalf("expected empty unchanged, got: %q", got)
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
}
