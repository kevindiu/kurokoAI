package scheduler

import "testing"

func TestValidateExpr(t *testing.T) {
	s := New(nil, nil, nil, nil)
	valid := []string{
		"0 9 * * *",
		"*/15 * * * *",
		"0 9 * * 1",
		"@hourly",
		"@daily",
		"@every 30m",
	}
	for _, expr := range valid {
		if next, err := s.ValidateExpr(expr); err != nil || next.IsZero() {
			t.Errorf("expected valid cron %q, got next=%v err=%v", expr, next, err)
		}
	}
	if _, err := s.ValidateExpr("not a cron"); err == nil {
		t.Fatalf("expected invalid cron to fail")
	}
}
