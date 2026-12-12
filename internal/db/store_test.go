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
