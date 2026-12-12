package server

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRequireLoopback(t *testing.T) {
	handler := requireLoopback(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	cases := []struct {
		name       string
		remoteAddr string
		xff        string
		forwarded  string
		wantCode   int
	}{
		{"ipv4 loopback allowed", "127.0.0.1:54321", "", "", http.StatusOK},
		{"ipv6 loopback allowed", "[::1]:54321", "", "", http.StatusOK},
		{"external ipv4 blocked", "198.51.100.42:12345", "", "", http.StatusForbidden},
		{"rfc1918 lan blocked", "10.0.0.5:12345", "", "", http.StatusForbidden},
		{"proxied loopback via X-Forwarded-For blocked", "127.0.0.1:54321", "203.0.113.9", "", http.StatusForbidden},
		{"proxied loopback via Forwarded blocked", "127.0.0.1:54321", "", "for=203.0.113.9", http.StatusForbidden},
		{"malformed remoteAddr blocked", "not-an-ip", "", "", http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/internal/ai", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if tc.forwarded != "" {
				req.Header.Set("Forwarded", tc.forwarded)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("got status %d, want %d (body=%s)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestIsHTTPS(t *testing.T) {
	rPlain := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
	if isHTTPS(rPlain) {
		t.Fatal("expected plain HTTP request to return false")
	}

	rForwarded := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	rForwarded.Header.Set("X-Forwarded-Proto", "https")
	if !isHTTPS(rForwarded) {
		t.Fatal("expected X-Forwarded-Proto=https to return true")
	}

	rTLS := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	rTLS.TLS = &tls.ConnectionState{}
	if !isHTTPS(rTLS) {
		t.Fatal("expected direct TLS request to return true")
	}
}

func TestServerWaitBackground(t *testing.T) {
	s := &Server{}
	var done atomic.Bool
	s.runBG(func() {
		time.Sleep(30 * time.Millisecond)
		done.Store(true)
	})
	s.WaitBackground(time.Second)
	if !done.Load() {
		t.Fatal("expected WaitBackground to wait until background goroutine completed")
	}
}
