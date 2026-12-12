package harness

import (
	"net"
	"testing"
)

func TestValidateExternalURL_BlocksSSRFTargets(t *testing.T) {
	blocked := []string{
		"file:///etc/passwd",
		"gopher://127.0.0.1:70/",
		"http://localhost/admin",
		"http://localhost:8080/api/settings",
		"http://db.local/status",
		"http://metadata.internal/latest",
		"http://127.0.0.1:8080/internal/ai",
		"http://[::1]:8080/internal/ai",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/secret",
		"http://172.16.0.5/internal",
		"http://192.168.1.1/router",
		"http://100.64.0.1/tailscale",
		"http://0.0.0.0/",
	}
	for _, raw := range blocked {
		if err := validateExternalURL(t.Context(), raw); err == nil {
			t.Errorf("expected SSRF target %q to be blocked, but it was allowed", raw)
		}
	}
}

func TestValidateExternalURL_AllowsPublicIP(t *testing.T) {
	allowed := []string{
		"https://1.1.1.1/",
		"http://93.184.216.34/index.html",
	}
	for _, raw := range allowed {
		if err := validateExternalURL(t.Context(), raw); err != nil {
			t.Errorf("expected public URL %q to be allowed, got error: %v", raw, err)
		}
	}
}

func TestIsBlockedIP(t *testing.T) {
	cases := []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true},
		{"::1", true},
		{"10.1.2.3", true},
		{"172.20.1.1", true},
		{"192.168.0.1", true},
		{"169.254.169.254", true},
		{"100.64.10.5", true},
		{"0.0.0.0", true},
		{"fe80::1", true},
		{"fc00::1", true},
		{"1.1.1.1", false},
		{"8.8.8.8", false},
		{"2606:4700:4700::1111", false},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("failed parsing test IP %q", tc.ip)
		}
		if got := isBlockedIP(ip); got != tc.blocked {
			t.Errorf("isBlockedIP(%s) = %v, want %v", tc.ip, got, tc.blocked)
		}
	}
}
