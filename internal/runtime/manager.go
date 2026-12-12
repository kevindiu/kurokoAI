package appruntime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
)

// ProcessStats reports live observability telemetry for a Topic App subprocess.
type ProcessStats struct {
	Running       bool       `json:"running"`
	PID           int        `json:"pid,omitempty"`
	UptimeSeconds int64      `json:"uptime_seconds"`
	RSSKB         int64      `json:"rss_kb"`
	ColdStarts    int64      `json:"cold_starts"`
	LastUsed      *time.Time `json:"last_used,omitempty"`
}

type managedProc struct {
	slug       string
	socketPath string
	token      string
	cmd        *exec.Cmd
	startedAt  time.Time
	lastUsed   time.Time
	done       chan struct{}
}

// Manager supervises compiled Go Topic Web App subprocesses inside the same container,
// providing ~20ms Unix-socket cold starts, idle scale-to-zero, secret isolation, and
// path-scoped CSP reverse proxying under /apps/{slug}/.
type Manager struct {
	cfg        *config.Config
	store      *db.Store
	mu         sync.Mutex
	procs      map[string]*managedProc
	coldStarts map[string]int64
	locks      map[string]*sync.Mutex
	stopOnce   sync.Once
	stopCh     chan struct{}
}

func NewManager(cfg *config.Config, store *db.Store) *Manager {
	m := &Manager{
		cfg:        cfg,
		store:      store,
		procs:      make(map[string]*managedProc),
		coldStarts: make(map[string]int64),
		locks:      make(map[string]*sync.Mutex),
		stopCh:     make(chan struct{}),
	}
	go m.idleReaper()
	return m
}

func (m *Manager) slugLock(slug string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.locks[slug]
	if !ok {
		l = &sync.Mutex{}
		m.locks[slug] = l
	}
	return l
}

// AppDir returns the persistent directory for a topic's generated app sources and releases.
func (m *Manager) AppDir(slug string) string {
	return filepath.Join(m.cfg.DataDir, "apps", slug)
}

// CurrentBinary returns the path to the active compiled Go binary for a topic slug.
func (m *Manager) CurrentBinary(slug string) string {
	return filepath.Join(m.AppDir(slug), "current", "app.bin")
}

// CurrentSource returns the path to the active main.go source for a topic slug.
func (m *Manager) CurrentSource(slug string) string {
	return filepath.Join(m.AppDir(slug), "current", "src", "main.go")
}

// RepoDir returns the embedded Git repository directory for a topic's generated source code.
func (m *Manager) RepoDir(slug string) string {
	return filepath.Join(m.AppDir(slug), "repo")
}

// LogFile returns the runtime stdout/stderr log path for a topic subprocess.
func (m *Manager) LogFile(slug string) string {
	return filepath.Join(m.AppDir(slug), "runtime.log")
}

// Status returns live process telemetry (running/sleeping, PID, RSS memory, uptime, cold-start count).
func (m *Manager) Status(slug string) ProcessStats {
	m.mu.Lock()
	p, ok := m.procs[slug]
	starts := m.coldStarts[slug]
	m.mu.Unlock()

	if !ok {
		return ProcessStats{Running: false, ColdStarts: starts}
	}
	select {
	case <-p.done:
		return ProcessStats{Running: false, ColdStarts: starts}
	default:
	}

	pid := 0
	var rssKB int64
	if p.cmd != nil && p.cmd.Process != nil {
		pid = p.cmd.Process.Pid
		rssKB = readProcessRSSKB(pid)
	}
	last := p.lastUsed
	return ProcessStats{
		Running:       true,
		PID:           pid,
		UptimeSeconds: int64(time.Since(p.startedAt).Seconds()),
		RSSKB:         rssKB,
		ColdStarts:    starts,
		LastUsed:      &last,
	}
}

// StreamLogs sends recent log lines and then tails new lines appended to runtime.log until ctx is cancelled.
func (m *Manager) StreamLogs(ctx context.Context, slug string, onChunk func(string)) error {
	logPath := m.LogFile(slug)
	var offset int64
	if info, err := os.Stat(logPath); err == nil {
		if info.Size() > 32*1024 {
			offset = info.Size() - 32*1024
		}
	}

	readNew := func() {
		f, err := os.Open(logPath)
		if err != nil {
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.Size() <= offset {
			return
		}
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return
		}
		buf, err := io.ReadAll(io.LimitReader(f, 64*1024))
		if err == nil && len(buf) > 0 {
			offset += int64(len(buf))
			onChunk(string(buf))
		}
	}

	readNew()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			readNew()
		}
	}
}

func readProcessRSSKB(pid int) int64 {
	if pid <= 0 {
		return 0
	}
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	v, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return v
}

// ValidateAppToken checks whether a callback token matches an active running subprocess.
func (m *Manager) ValidateAppToken(slug, token string) bool {
	if slug == "" || token == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.procs[slug]
	return ok && p.token == token
}

// EnsureRunning wakes a topic's Go subprocess over a Unix socket if it is sleeping, returning its socket path.
func (m *Manager) EnsureRunning(ctx context.Context, topic *db.Topic) (string, error) {
	lock := m.slugLock(topic.Slug)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	if p, ok := m.procs[topic.Slug]; ok {
		select {
		case <-p.done:
			delete(m.procs, topic.Slug)
		default:
			p.lastUsed = time.Now()
			sock := p.socketPath
			m.mu.Unlock()
			return sock, nil
		}
	}
	m.mu.Unlock()

	binPath := m.CurrentBinary(topic.Slug)
	if _, err := os.Stat(binPath); err != nil {
		return "", fmt.Errorf("topic app binary not found for %q: %w", topic.Slug, err)
	}

	creds, err := m.store.ProvisionTopicDB(ctx, topic)
	if err != nil {
		return "", fmt.Errorf("provision topic db: %w", err)
	}

	sockPath := filepath.Join(m.cfg.SocketDir, topic.Slug+".sock")
	_ = os.Remove(sockPath)
	token := newToken()

	cmd := exec.Command(binPath)
	cmd.Dir = filepath.Dir(binPath)
	// STRICT SECRET ISOLATION: child apps NEVER inherit host LLM keys or master DB credentials.
	// Only this topic's own Secrets Vault entries are injected as SECRET_<KEY>.
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"APP_SOCKET=" + sockPath,
		"APP_BASE_PATH=/apps/" + topic.Slug,
		"APP_DATABASE_URL=" + creds.DSN,
		"APP_TOKEN=" + token,
		"APP_SLUG=" + topic.Slug,
		"HARNESS_INTERNAL_URL=http://127.0.0.1:" + m.cfg.Port,
	}
	if m.store != nil {
		if secrets, err := m.store.ListTopicSecrets(ctx, topic.ID, true); err == nil {
			for _, sec := range secrets {
				env = append(env, "SECRET_"+sec.Key+"="+sec.Value)
			}
		}
	}
	cmd.Env = env

	logFile, _ := os.OpenFile(m.LogFile(topic.Slug), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if logFile != nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}

	if err := cmd.Start(); err != nil {
		if logFile != nil {
			_ = logFile.Close()
		}
		return "", fmt.Errorf("start topic app %q: %w", topic.Slug, err)
	}

	now := time.Now()
	proc := &managedProc{
		slug:       topic.Slug,
		socketPath: sockPath,
		token:      token,
		cmd:        cmd,
		startedAt:  now,
		lastUsed:   now,
		done:       make(chan struct{}),
	}

	go func() {
		_ = cmd.Wait()
		if logFile != nil {
			_ = logFile.Close()
		}
		close(proc.done)
		m.mu.Lock()
		if cur, ok := m.procs[topic.Slug]; ok && cur == proc {
			delete(m.procs, topic.Slug)
		}
		m.mu.Unlock()
	}()

	if err := WaitForSocketHealth(ctx, sockPath, proc.done, 5*time.Second); err != nil {
		_ = cmd.Process.Kill()
		return "", fmt.Errorf("topic app %q failed health check: %w", topic.Slug, err)
	}

	m.mu.Lock()
	m.procs[topic.Slug] = proc
	m.coldStarts[topic.Slug]++
	m.mu.Unlock()

	slog.Info("topic app cold-started", "slug", topic.Slug, "socket", sockPath)
	return sockPath, nil
}

// Stop gracefully shuts down a running topic subprocess.
func (m *Manager) Stop(slug string) {
	lock := m.slugLock(slug)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	p, ok := m.procs[slug]
	if ok {
		delete(m.procs, slug)
	}
	m.mu.Unlock()

	if !ok {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		_ = p.cmd.Process.Kill()
	}
	_ = os.Remove(p.socketPath)
}

// Restart stops any running instance so the next request or immediate call boots the new release.
func (m *Manager) Restart(ctx context.Context, topic *db.Topic) error {
	m.Stop(topic.Slug)
	_, err := m.EnsureRunning(ctx, topic)
	return err
}

// StopAll terminates all running topic subprocesses on server shutdown.
func (m *Manager) StopAll() {
	m.stopOnce.Do(func() { close(m.stopCh) })
	m.mu.Lock()
	slugs := make([]string, 0, len(m.procs))
	for slug := range m.procs {
		slugs = append(slugs, slug)
	}
	m.mu.Unlock()
	for _, slug := range slugs {
		m.Stop(slug)
	}
}

func (m *Manager) idleReaper() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			cutoff := time.Now().Add(-m.cfg.AppIdleTimeout)
			m.mu.Lock()
			var idle []string
			for slug, p := range m.procs {
				if p.lastUsed.Before(cutoff) {
					idle = append(idle, slug)
				}
			}
			m.mu.Unlock()
			for _, slug := range idle {
				slog.Info("sleeping idle topic app (scale-to-zero)", "slug", slug)
				m.Stop(slug)
			}
		}
	}
}

// FetchMetaState calls GET /_meta/state on a topic's running app over its Unix socket.
func (m *Manager) FetchMetaState(ctx context.Context, topic *db.Topic) (string, error) {
	if topic.AppStatus != "ready" {
		return "", nil
	}
	sock, err := m.EnsureRunning(ctx, topic)
	if err != nil {
		return "", err
	}
	client := UnixHTTPClient(sock, 3*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/_meta/state", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// CallEndpoint allows the Chat Agent to invoke an HTTP endpoint on a topic's app directly over Unix socket.
func (m *Manager) CallEndpoint(ctx context.Context, topic *db.Topic, method, path, body string) (int, string, error) {
	sock, err := m.EnsureRunning(ctx, topic)
	if err != nil {
		return 0, "", err
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	client := UnixHTTPClient(sock, 10*time.Second)
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, bodyReader)
	if err != nil {
		return 0, "", err
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	return resp.StatusCode, string(out), err
}

// ServeSubPath handles reverse proxying /apps/{slug}/... to the topic's Go subprocess over Unix socket,
// enforcing path-scoped CSP so same-origin sub-path apps cannot access /api/* or sibling apps.
func (m *Manager) ServeSubPath(w http.ResponseWriter, r *http.Request, topic *db.Topic) {
	prefix := "/apps/" + topic.Slug
	// Normalize /apps/{slug} -> /apps/{slug}/ so relative URLs and <base> work seamlessly
	if r.URL.Path == prefix {
		target := prefix + "/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		return
	}

	sock, err := m.EnsureRunning(r.Context(), topic)
	if err != nil {
		http.Error(w, "App is currently unavailable: "+err.Error(), http.StatusBadGateway)
		return
	}

	origin := requestOrigin(r)
	appOriginPrefix := origin + prefix + "/"
	// Path-scoped CSP: restricts fetch/SSE/forms strictly to /apps/{slug}/ and blocks /api/*
	csp := fmt.Sprintf(
		"default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src %s; form-action %s; frame-ancestors 'self'",
		appOriginPrefix, appOriginPrefix,
	)

	targetURL, _ := url.Parse("http://unix")
	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	proxy.FlushInterval = -1 // Critical for Datastar SSE real-time streaming!
	proxy.Transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", sock)
		},
	}
	proxy.ModifyResponse = func(resp *http.Response) error {
		resp.Header.Set("Content-Security-Policy", csp)
		resp.Header.Set("X-Content-Type-Options", "nosniff")
		return nil
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
		slog.Warn("app proxy error", "slug", topic.Slug, "err", proxyErr)
		http.Error(rw, "App proxy error: "+proxyErr.Error(), http.StatusBadGateway)
	}

	http.StripPrefix(prefix, proxy).ServeHTTP(w, r)
}

// WaitForSocketHealth polls GET /_health over a Unix domain socket until ready or timeout.
func WaitForSocketHealth(ctx context.Context, sockPath string, done <-chan struct{}, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := UnixHTTPClient(sockPath, 500*time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return errors.New("process exited before becoming healthy")
		default:
		}
		resp, err := client.Get("http://unix/_health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s", sockPath)
}

// UnixHTTPClient returns an http.Client wired to dial a Unix Domain Socket.
func UnixHTTPClient(sockPath string, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", sockPath)
			},
		},
	}
}

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
