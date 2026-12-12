package appkit

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newTestApp(t *testing.T, cfg Config) *App {
	t.Helper()
	t.Setenv("APP_BASE_PATH", "/apps/budget-app/")
	t.Setenv("APP_DATABASE_URL", "")
	t.Setenv("APP_SOCKET", "")
	t.Setenv("APP_SLUG", "budget-app")
	t.Setenv("APP_TOKEN", "tok-123")
	t.Setenv("HARNESS_INTERNAL_URL", "http://127.0.0.1:8080")
	t.Setenv("APP_BLOB_DIR", t.TempDir())

	app, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return app
}

func TestAppHealthAndMetaState(t *testing.T) {
	// Default MetaState
	app := newTestApp(t, Config{Title: "My Budget"})
	rec := httptest.NewRecorder()
	app.Mux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_health", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != `{"status":"ok"}` {
		t.Fatalf("unexpected /_health: %d %q", rec.Code, rec.Body.String())
	}

	recMeta := httptest.NewRecorder()
	app.Mux().ServeHTTP(recMeta, httptest.NewRequest(http.MethodGet, "/_meta/state", nil))
	if recMeta.Code != http.StatusOK || !strings.Contains(recMeta.Body.String(), `"My Budget"`) {
		t.Fatalf("unexpected default /_meta/state: %d %q", recMeta.Code, recMeta.Body.String())
	}

	// Custom MetaState success & error
	appCustom := newTestApp(t, Config{
		Title: "Custom",
		MetaState: func(ctx context.Context) (any, error) {
			return map[string]any{"items": 42}, nil
		},
	})
	recC := httptest.NewRecorder()
	appCustom.Mux().ServeHTTP(recC, httptest.NewRequest(http.MethodGet, "/_meta/state", nil))
	if recC.Code != http.StatusOK || !strings.Contains(recC.Body.String(), `"items":42`) {
		t.Fatalf("unexpected custom /_meta/state: %d %q", recC.Code, recC.Body.String())
	}

	appErr := newTestApp(t, Config{
		MetaState: func(ctx context.Context) (any, error) {
			return nil, errors.New("db offline")
		},
	})
	recE := httptest.NewRecorder()
	appErr.Mux().ServeHTTP(recE, httptest.NewRequest(http.MethodGet, "/_meta/state", nil))
	if recE.Code != http.StatusInternalServerError || !strings.Contains(recE.Body.String(), "db offline") {
		t.Fatalf("unexpected error /_meta/state: %d %q", recE.Code, recE.Body.String())
	}
}

func TestAppURLAndSecret(t *testing.T) {
	app := newTestApp(t, Config{})
	if app.BasePath() != "/apps/budget-app" {
		t.Fatalf("expected trimmed BasePath, got %q", app.BasePath())
	}
	if got := app.URL("/"); got != "/apps/budget-app/" {
		t.Fatalf("URL(/) = %q", got)
	}
	if got := app.URL("items"); got != "/apps/budget-app/items" {
		t.Fatalf("URL(items) = %q", got)
	}
	if got := app.URL("/items/1"); got != "/apps/budget-app/items/1" {
		t.Fatalf("URL(/items/1) = %q", got)
	}

	t.Setenv("SECRET_STRIPE_KEY", "sk_test_xyz")
	if got := app.Secret("stripe_key"); got != "sk_test_xyz" {
		t.Fatalf("Secret(stripe_key) = %q", got)
	}
	if got := app.Secret("SECRET_STRIPE_KEY"); got != "sk_test_xyz" {
		t.Fatalf("Secret(SECRET_STRIPE_KEY) = %q", got)
	}
	if got := app.Secret("   "); got != "" {
		t.Fatalf("expected empty secret for blank key, got %q", got)
	}
}

func TestRenderPageAndPanicRecovery(t *testing.T) {
	app := newTestApp(t, Config{Title: "Default <Title>"})

	rec := httptest.NewRecorder()
	app.RenderPageWithHead(rec, "", `<style>.x{color:red}</style>`, `<main id="root">Hi</main>`)
	body := rec.Body.String()
	if !strings.Contains(body, `<base href="/apps/budget-app/" />`) {
		t.Fatalf("missing base href in rendered page: %s", body)
	}
	if !strings.Contains(body, `<title>Default &lt;Title&gt;</title>`) {
		t.Fatalf("expected escaped title in rendered page: %s", body)
	}
	if !strings.Contains(body, `/assets/datastar.js`) || !strings.Contains(body, `/assets/appkit.css`) {
		t.Fatalf("missing offline asset tags in rendered page")
	}

	// Panic recovery returns self-healing HTML card posting kuroko:fix_error
	app.HandleFunc("GET /boom", func(w http.ResponseWriter, r *http.Request) {
		panic("nil pointer dereference")
	})
	recPanic := httptest.NewRecorder()
	app.withRecovery(app.Mux()).ServeHTTP(recPanic, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if recPanic.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic, got %d", recPanic.Code)
	}
	if !strings.Contains(recPanic.Body.String(), "kuroko:fix_error") || !strings.Contains(recPanic.Body.String(), "nil pointer dereference") {
		t.Fatalf("expected self-heal card with error details, got: %s", recPanic.Body.String())
	}
}

func TestSSEAndReadSignals(t *testing.T) {
	app := newTestApp(t, Config{})
	rec := httptest.NewRecorder()
	sse, err := app.SSE(rec, httptest.NewRequest(http.MethodGet, "/events", nil))
	if err != nil {
		t.Fatalf("SSE: %v", err)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if err := sse.PatchElements("#list", "inner", "<ul>\n<li>Item 1</li>\n</ul>"); err != nil {
		t.Fatalf("PatchElements: %v", err)
	}
	if err := sse.PatchSignals(map[string]any{"count": 3, "open": true}); err != nil {
		t.Fatalf("PatchSignals: %v", err)
	}

	out := rec.Body.String()
	for _, want := range []string{
		"event: datastar-patch-elements\n",
		"data: selector #list\n",
		"data: mode inner\n",
		"data: elements <ul>\n",
		"data: elements <li>Item 1</li>\n",
		"event: datastar-patch-signals\n",
		`data: signals {"count":3,"open":true}`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("SSE output missing %q:\n%s", want, out)
		}
	}

	// ReadSignals from GET query string
	type sig struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	var s1 sig
	getReq := httptest.NewRequest(http.MethodGet, "/action?datastar="+url.QueryEscape(`{"name":"milk","count":2}`), nil)
	if err := ReadSignals(getReq, &s1); err != nil || s1.Name != "milk" || s1.Count != 2 {
		t.Fatalf("ReadSignals GET failed: %+v err=%v", s1, err)
	}

	// ReadSignals from POST JSON body
	var s2 sig
	postReq := httptest.NewRequest(http.MethodPost, "/action", strings.NewReader(`{"name":"eggs","count":12}`))
	if err := ReadSignals(postReq, &s2); err != nil || s2.Name != "eggs" || s2.Count != 12 {
		t.Fatalf("ReadSignals POST failed: %+v err=%v", s2, err)
	}

	// Empty POST body is not an error
	var s3 sig
	if err := ReadSignals(httptest.NewRequest(http.MethodPost, "/action", nil), &s3); err != nil {
		t.Fatalf("ReadSignals empty POST should succeed, got %v", err)
	}
}

func TestInternalRPCs_AskAI_Notify_PublishEvent_EmitStateChange(t *testing.T) {
	orig := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = orig })

	appEventCh := make(chan string, 1)
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("X-App-Token") != "tok-123" {
			return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader("unauthorized")), Request: req}, nil
		}
		raw, _ := io.ReadAll(req.Body)
		switch req.URL.Path {
		case "/internal/ai":
			var body map[string]string
			_ = json.Unmarshal(raw, &body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"text":"categorized:groceries"}`)),
				Request:    req,
			}, nil
		case "/internal/notify":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"delivered":1}`)), Request: req}, nil
		case "/internal/event":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"delivered":2}`)), Request: req}, nil
		case "/internal/app-event":
			appEventCh <- string(raw)
			return &http.Response{StatusCode: http.StatusAccepted, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("not found")), Request: req}, nil
		}
	})

	app := newTestApp(t, Config{})

	ans, err := app.AskAI(context.Background(), "sys", "categorize milk")
	if err != nil || ans != "categorized:groceries" {
		t.Fatalf("AskAI = %q err=%v", ans, err)
	}
	if err := app.Notify(context.Background(), "Budget Alert", "Over limit"); err != nil {
		t.Fatalf("Notify failed: %v", err)
	}
	if err := app.PublishEvent(context.Background(), "expense.added", map[string]any{"amount": 50}); err != nil {
		t.Fatalf("PublishEvent failed: %v", err)
	}
	app.EmitStateChange(context.Background(), "Added $50 expense", map[string]any{"amount": 50})
	select {
	case got := <-appEventCh:
		if !strings.Contains(got, `"Added $50 expense"`) {
			t.Fatalf("unexpected app-event payload: %s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for EmitStateChange HTTP call")
	}
}
