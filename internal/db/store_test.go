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
	// Tampered ciphertext must fail authentication
	if _, err := decryptSecret(key, enc+"AAAA"); err == nil {
		t.Fatal("expected tampered ciphertext to fail decryption")
	}
	// Wrong key must fail decryption
	wrongKey := make([]byte, 32)
	if _, err := decryptSecret(wrongKey, enc); err == nil {
		t.Fatal("expected decryption with wrong key to fail")
	}
	// Empty value stays empty
	if got, err := encryptSecret(key, ""); err != nil || got != "" {
		t.Fatalf("expected empty string unchanged, got %q err=%v", got, err)
	}
}

func TestReplaceAndExtractDBName(t *testing.T) {
	dsn := "postgres://kuroko:pass@db.internal:5432/kuroko_main?sslmode=require"
	if got := extractDBName(dsn); got != "kuroko_main" {
		t.Fatalf("extractDBName = %q, want kuroko_main", got)
	}
	replaced, err := replaceDBName(dsn, "kuroko_app_abc123")
	if err != nil {
		t.Fatalf("replaceDBName: %v", err)
	}
	want := "postgres://kuroko:pass@db.internal:5432/kuroko_app_abc123?sslmode=require"
	if replaced != want {
		t.Fatalf("replaceDBName = %q, want %q", replaced, want)
	}
}
