package db

import "testing"

func TestSanitizeSlug(t *testing.T) {
	cases := map[string]string{
		"Tokyo Trip 2026!":   "tokyo-trip-2026",
		"  my_budget--app  ": "my-budget-app",
		"你好世界":               "",
	}
	for in, want := range cases {
		if got := SanitizeSlug(in); got != want {
			t.Errorf("SanitizeSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildTopicDSN(t *testing.T) {
	admin := "postgres://kuroko:adminpass@postgres:5432/kuroko?sslmode=disable"
	got, err := buildTopicDSN(admin, "kuroko_app_1234", "secret99", "kuroko_app_1234")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	want := "postgres://kuroko_app_1234:secret99@postgres:5432/kuroko_app_1234?sslmode=disable"
	if got != want {
		t.Fatalf("buildTopicDSN = %q, want %q", got, want)
	}
}

func TestEncryptDecryptSecret(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	plain := "sk-live-super-secret-token-999"
	enc, err := encryptSecret(key, plain)
	if err != nil {
		t.Fatalf("encryptSecret: %v", err)
	}
	if enc == plain || enc[:7] != encPrefix {
		t.Fatalf("expected encrypted prefix, got %q", enc)
	}
	dec, err := decryptSecret(key, enc)
	if err != nil {
		t.Fatalf("decryptSecret: %v", err)
	}
	if dec != plain {
		t.Fatalf("decryptSecret = %q, want %q", dec, plain)
	}
	// Legacy plaintext passes through transparently
	legacy, err := decryptSecret(key, "sk-plain-legacy")
	if err != nil || legacy != "sk-plain-legacy" {
		t.Fatalf("expected legacy plaintext passthrough, got %q err=%v", legacy, err)
	}
}
