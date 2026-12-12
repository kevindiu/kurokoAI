package appruntime

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
)

func TestServeSubPath_PathScopedCSPAndStripPrefix(t *testing.T) {
	sockDir, err := os.MkdirTemp("/tmp", "kuroko-rt-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	sockPath := filepath.Join(sockDir, "demo.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	appMux := http.NewServeMux()
	appMux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello from unix app"))
	})
	srv := &http.Server{Handler: appMux}
	go srv.Serve(ln)
	defer srv.Close()

	mgr := &Manager{
		cfg: &config.Config{AppIdleTimeout: time.Minute},
		procs: map[string]*managedProc{
			"demo": {
				slug:       "demo",
				socketPath: sockPath,
				lastUsed:   time.Now(),
				done:       make(chan struct{}),
			},
		},
		locks:  map[string]*sync.Mutex{},
		stopCh: make(chan struct{}),
	}
	topic := &db.Topic{Slug: "demo", AppStatus: "ready"}

	// 1. Trailing-slash redirect on /apps/demo -> /apps/demo/
	recRedirect := httptest.NewRecorder()
	reqRedirect := httptest.NewRequest(http.MethodGet, "http://example.com/apps/demo", nil)
	mgr.ServeSubPath(recRedirect, reqRedirect, topic)
	if recRedirect.Code != http.StatusTemporaryRedirect || recRedirect.Header().Get("Location") != "/apps/demo/" {
		t.Fatalf("expected redirect to /apps/demo/, got %d loc=%q", recRedirect.Code, recRedirect.Header().Get("Location"))
	}

	// 2. Proxied request strips /apps/demo prefix and injects path-scoped CSP
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://example.com/apps/demo/hello", nil)
	mgr.ServeSubPath(rec, req, topic)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "hello from unix app" {
		t.Fatalf("unexpected proxied body: %q", rec.Body.String())
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "connect-src http://example.com/apps/demo/") {
		t.Fatalf("expected path-scoped connect-src in CSP, got: %q", csp)
	}
	if !strings.Contains(csp, "form-action http://example.com/apps/demo/") {
		t.Fatalf("expected path-scoped form-action in CSP, got: %q", csp)
	}
}

func TestCrashLoopCircuitBreaker(t *testing.T) {
	trippedCh := make(chan int, 1)
	mgr := &Manager{
		cfg:         &config.Config{AppMemLimit: "128MiB"},
		procs:       map[string]*managedProc{},
		coldStarts:  map[string]int64{},
		crashes:     map[string][]time.Time{},
		circuitOpen: map[string]bool{},
		stopping:    map[string]bool{},
		locks:       map[string]*sync.Mutex{},
		stopCh:      make(chan struct{}),
	}
	mgr.SetCircuitTrippedHook(func(slug string, count int) {
		trippedCh <- count
	})

	if tripped, _ := mgr.recordUnexpectedExit("bad-app"); tripped {
		t.Fatal("should not trip on 1st crash")
	}
	if tripped, _ := mgr.recordUnexpectedExit("bad-app"); tripped {
		t.Fatal("should not trip on 2nd crash")
	}
	if tripped, count := mgr.recordUnexpectedExit("bad-app"); !tripped || count != 3 {
		t.Fatalf("expected trip on 3rd crash, got tripped=%v count=%d", tripped, count)
	}
	if !mgr.Status("bad-app").CircuitOpen {
		t.Fatal("expected Status().CircuitOpen to be true")
	}
	if _, err := mgr.EnsureRunning(t.Context(), &db.Topic{Slug: "bad-app"}); err != ErrCircuitOpen {
		t.Fatalf("expected ErrCircuitOpen, got %v", err)
	}
	select {
	case cnt := <-trippedCh:
		if cnt != 3 {
			t.Fatalf("expected hook crash count 3, got %d", cnt)
		}
	case <-time.After(time.Second):
		t.Fatal("expected circuit tripped hook to fire")
	}

	mgr.ResetCircuit("bad-app")
	if mgr.Status("bad-app").CircuitOpen {
		t.Fatal("expected circuit breaker to be closed after ResetCircuit")
	}
}

func TestValidateAppToken_ProdAndPreview(t *testing.T) {
	mgr := &Manager{
		procs: map[string]*managedProc{
			"budget":         {slug: "budget", token: "prod-secret-token"},
			"budget~preview": {slug: "budget~preview", token: "preview-secret-token"},
		},
	}

	if !mgr.ValidateAppToken("budget", "prod-secret-token") {
		t.Fatal("expected production token to validate")
	}
	if !mgr.ValidateAppToken("budget", "preview-secret-token") {
		t.Fatal("expected preview token to validate for the same APP_SLUG")
	}
	if mgr.ValidateAppToken("budget", "wrong-token") {
		t.Fatal("expected wrong token to be rejected")
	}
	if mgr.ValidateAppToken("other", "prod-secret-token") {
		t.Fatal("expected token from another topic to be rejected")
	}
	if mgr.ValidateAppToken("", "prod-secret-token") || mgr.ValidateAppToken("budget", "") {
		t.Fatal("expected empty slug or empty token to be rejected")
	}
}

func TestManagerHelpers_UpdateParamsHasPreviewAndOrigin(t *testing.T) {
	tmp := t.TempDir()
	mgr := &Manager{
		cfg: &config.Config{DataDir: tmp, AppMemLimit: "128MiB"},
	}

	// UpdateParams propagates to Status().MemLimit
	mgr.UpdateParams(config.RuntimeParams{
		AppMemLimit:             "256MiB",
		CircuitBreakerThreshold: 5,
		CircuitBreakerWindowSec: 120,
	})
	if st := mgr.Status("demo"); st.MemLimit != "256MiB" || st.Running {
		t.Fatalf("unexpected status after UpdateParams: %+v", st)
	}

	// HasPreview reflects presence of preview/app.bin
	if mgr.HasPreview("demo") {
		t.Fatal("expected HasPreview=false before binary exists")
	}
	prevBin := filepath.Join(mgr.PreviewDir("demo"), "app.bin")
	if err := os.MkdirAll(filepath.Dir(prevBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prevBin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !mgr.HasPreview("demo") {
		t.Fatal("expected HasPreview=true after creating preview binary")
	}

	// requestOrigin respects X-Forwarded-Proto
	reqPlain := httptest.NewRequest(http.MethodGet, "http://paas.local:8080/apps/demo/", nil)
	if got := requestOrigin(reqPlain); got != "http://paas.local:8080" {
		t.Fatalf("requestOrigin(http) = %q", got)
	}
	reqHTTPS := httptest.NewRequest(http.MethodGet, "http://paas.example.com/apps/demo/", nil)
	reqHTTPS.Header.Set("X-Forwarded-Proto", "https")
	if got := requestOrigin(reqHTTPS); got != "https://paas.example.com" {
		t.Fatalf("requestOrigin(https) = %q", got)
	}
}
