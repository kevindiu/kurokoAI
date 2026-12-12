package appkit

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config configures a KurokoAI generated Go Topic Web App.
type Config struct {
	Title     string
	Subtitle  string
	Icon      string
	MetaState func(ctx context.Context) (any, error)
}

// App is the standard runtime wrapper for every AI-generated Go Topic Web App.
// It binds a Unix Domain Socket, connects to the topic's isolated PostgreSQL database,
// provides Datastar v1 SSE helpers, and wraps handlers with self-healing panic recovery.
type App struct {
	cfg                Config
	mux                *http.ServeMux
	pool               *pgxpool.Pool
	socketPath         string
	basePath           string
	databaseURL        string
	blobDir            string
	appToken           string
	appSlug            string
	harnessInternalURL string
}

// New creates a new App configured from the environment variables injected by kurokoAI.
func New(cfg Config) (*App, error) {
	if cfg.Title == "" {
		cfg.Title = "Kuroko App"
	}
	if cfg.Icon == "" {
		cfg.Icon = "✨"
	}

	basePath := strings.TrimRight(os.Getenv("APP_BASE_PATH"), "/")
	a := &App{
		cfg:                cfg,
		mux:                http.NewServeMux(),
		socketPath:         os.Getenv("APP_SOCKET"),
		basePath:           basePath,
		databaseURL:        os.Getenv("APP_DATABASE_URL"),
		blobDir:            os.Getenv("APP_BLOB_DIR"),
		appToken:           os.Getenv("APP_TOKEN"),
		appSlug:            os.Getenv("APP_SLUG"),
		harnessInternalURL: strings.TrimRight(os.Getenv("HARNESS_INTERNAL_URL"), "/"),
	}

	if a.databaseURL != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		poolCfg, err := pgxpool.ParseConfig(a.databaseURL)
		if err != nil {
			return nil, fmt.Errorf("parse APP_DATABASE_URL: %w", err)
		}
		// Keep pools lightweight (configurable via APP_PG_MAX_CONNS, default 4)
		maxConns := int32(4)
		if v := os.Getenv("APP_PG_MAX_CONNS"); v != "" {
			if n, parseErr := strconv.Atoi(v); parseErr == nil && n > 0 && n <= 32 {
				maxConns = int32(n)
			}
		}
		poolCfg.MaxConns = maxConns
		poolCfg.MinConns = 0
		poolCfg.MaxConnIdleTime = 2 * time.Minute

		pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
		if err != nil {
			return nil, fmt.Errorf("connect topic postgres: %w", err)
		}
		if err := pool.Ping(ctx); err != nil {
			pool.Close()
			return nil, fmt.Errorf("ping topic postgres: %w", err)
		}
		a.pool = pool
	}

	// Register standard harness contract endpoints
	a.mux.HandleFunc("GET /_health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	a.mux.HandleFunc("GET /_meta/state", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if a.cfg.MetaState == nil {
			_, _ = w.Write([]byte(`{"title":` + jsonString(a.cfg.Title) + `}`))
			return
		}
		data, err := a.cfg.MetaState(r.Context())
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(data)
	})

	a.registerBlobRoute()

	return a, nil
}

// PG returns the topic's isolated PostgreSQL pgxpool.Pool.
func (a *App) PG() *pgxpool.Pool { return a.pool }

// Mux returns the underlying standard http.ServeMux (supports Go 1.22+ method+path patterns).
func (a *App) Mux() *http.ServeMux { return a.mux }

// Handle registers an http.Handler on the app mux.
func (a *App) Handle(pattern string, handler http.Handler) { a.mux.Handle(pattern, handler) }

// HandleFunc registers a handler function on the app mux.
func (a *App) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	a.mux.HandleFunc(pattern, handler)
}

// BasePath returns the sub-path prefix where this app is mounted (e.g. "/apps/tokyo-trip").
func (a *App) BasePath() string { return a.basePath }

// Secret retrieves a topic-scoped secret configured in the Topic's Secrets Vault
// (injected by the harness exclusively to this app as SECRET_<KEY>).
func (a *App) Secret(key string) string {
	k := strings.ToUpper(strings.TrimSpace(key))
	if k == "" {
		return ""
	}
	if !strings.HasPrefix(k, "SECRET_") {
		k = "SECRET_" + k
	}
	return os.Getenv(k)
}

// URL prefixes a relative route with the app's mounted sub-path (e.g. app.URL("/items") -> "/apps/tokyo-trip/items").
func (a *App) URL(path string) string {
	if path == "" || path == "/" {
		if a.basePath == "" {
			return "/"
		}
		return a.basePath + "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return a.basePath + path
}

// Run starts the HTTP server on APP_SOCKET (Unix domain socket) or APP_ADDR (TCP fallback)
// and shuts down gracefully on SIGINT/SIGTERM.
func (a *App) Run() error {
	defer func() {
		if a.pool != nil {
			a.pool.Close()
		}
	}()

	var ln net.Listener
	var err error
	if a.socketPath != "" {
		_ = os.MkdirAll(filepath.Dir(a.socketPath), 0o755)
		_ = os.Remove(a.socketPath)
		ln, err = net.Listen("unix", a.socketPath)
		if err != nil {
			return fmt.Errorf("listen unix %s: %w", a.socketPath, err)
		}
		defer os.Remove(a.socketPath)
	} else {
		addr := os.Getenv("APP_ADDR")
		if addr == "" {
			addr = "127.0.0.1:8090"
		}
		ln, err = net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("listen tcp %s: %w", addr, err)
		}
	}

	srv := &http.Server{
		Handler:           a.withRecovery(a.mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && serveErr != http.ErrServerClosed {
			errCh <- serveErr
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		slog.Info("topic app shutting down", "slug", a.appSlug, "signal", sig)
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case serveErr := <-errCh:
		return serveErr
	}
}

// withRecovery catches panics in generated app handlers and shows a friendly self-healing prompt
// that lets non-technical users trigger an automatic AI fix with 1 click.
func (a *App) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				stack := string(debug.Stack())
				errMsg := fmt.Sprintf("panic on %s %s: %v", r.Method, r.URL.Path, rec)
				slog.Error("topic app panic", "slug", a.appSlug, "err", errMsg, "stack", stack)

				payload, _ := json.Marshal(map[string]string{
					"type":  "kuroko:fix_error",
					"slug":  a.appSlug,
					"error": errMsg,
					"stack": stack,
				})
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><link rel="stylesheet" href="/assets/appkit.css"></head><body class="appkit-body"><div class="appkit-container"><div class="appkit-card" style="border-color:#fca5a5;background:#fef2f2;margin-top:2rem;"><h2 style="margin:0 0 0.5rem;color:#991b1b;">Oops — something hit a snag</h2><p style="color:#7f1d1d;margin:0 0 1rem;">%s</p><button class="appkit-btn appkit-btn-primary" onclick='window.parent.postMessage(%s, "*")'>Ask AI to Fix Automatically</button></div></div></body></html>`,
					html.EscapeString(errMsg), string(payload))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
