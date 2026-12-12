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
