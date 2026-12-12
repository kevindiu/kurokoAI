package appruntime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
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

// ErrCircuitOpen is returned when a Topic App has tripped the crash-loop circuit breaker (3+ crashes in 60s).
var ErrCircuitOpen = errors.New("circuit breaker tripped: app crashed repeatedly in the last 60s")

// ProcessStats reports live observability telemetry for a Topic App subprocess.
type ProcessStats struct {
	Running       bool       `json:"running"`
	PID           int        `json:"pid,omitempty"`
	UptimeSeconds int64      `json:"uptime_seconds"`
	RSSKB         int64      `json:"rss_kb"`
	MemLimit      string     `json:"mem_limit"`
	ColdStarts    int64      `json:"cold_starts"`
	CrashCount    int        `json:"crash_count"`
	CircuitOpen   bool       `json:"circuit_open"`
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
// providing ~20ms Unix-socket cold starts, idle scale-to-zero, secret isolation, GOMEMLIMIT caps,
// crash-loop circuit breaking, and path-scoped CSP reverse proxying under /apps/{slug}/.
type Manager struct {
	cfg              *config.Config
	store            *db.Store
	mu               sync.Mutex
	params           config.RuntimeParams
	procs            map[string]*managedProc
	coldStarts       map[string]int64
	crashes          map[string][]time.Time
	circuitOpen      map[string]bool
	stopping         map[string]bool
	locks            map[string]*sync.Mutex
	onCircuitTripped func(slug string, crashCount int)
	stopOnce         sync.Once
	stopCh           chan struct{}
}

func NewManager(cfg *config.Config, store *db.Store) *Manager {
	m := &Manager{
		cfg:         cfg,
		store:       store,
		params:      config.DefaultRuntimeParams(cfg),
		procs:       make(map[string]*managedProc),
		coldStarts:  make(map[string]int64),
		crashes:     make(map[string][]time.Time),
		circuitOpen: make(map[string]bool),
		stopping:    make(map[string]bool),
		locks:       make(map[string]*sync.Mutex),
		stopCh:      make(chan struct{}),
	}
	go m.idleReaper()
	return m
}

// UpdateParams hot-reloads runtime tuning parameters (idle timeout, GOMEMLIMIT, circuit breaker, etc.) without restart.
func (m *Manager) UpdateParams(p config.RuntimeParams) {
	m.mu.Lock()
	m.params = p
	m.mu.Unlock()
}

func (m *Manager) currentParams() config.RuntimeParams {
	m.mu.Lock()
	p := m.params
	m.mu.Unlock()
	if p.AppMemLimit == "" {
		p = config.DefaultRuntimeParams(m.cfg)
	}
	return p
}

// SetCircuitTrippedHook registers a callback fired whenever a topic app trips the crash-loop circuit breaker.
func (m *Manager) SetCircuitTrippedHook(fn func(slug string, crashCount int)) {
	m.mu.Lock()
	m.onCircuitTripped = fn
	m.mu.Unlock()
}

// ResetCircuit clears a tripped crash-loop circuit breaker for a topic slug.
func (m *Manager) ResetCircuit(slug string) {
	m.mu.Lock()
	delete(m.circuitOpen, slug)
	delete(m.crashes, slug)
	m.mu.Unlock()
}

// recordUnexpectedExit updates the configurable sliding crash window and trips the circuit breaker at threshold.
func (m *Manager) recordUnexpectedExit(slug string) (tripped bool, count int) {
	rp := m.currentParams()
	winSec := rp.CircuitBreakerWindowSec
	if winSec <= 0 {
		winSec = 60
	}
	thresh := rp.CircuitBreakerThreshold
	if thresh <= 0 {
		thresh = 3
	}
	now := time.Now()
	cutoff := now.Add(-time.Duration(winSec) * time.Second)
	m.mu.Lock()
	if m.stopping[slug] {
		m.mu.Unlock()
		return false, 0
	}
	var recent []time.Time
	for _, ts := range m.crashes[slug] {
		if ts.After(cutoff) {
			recent = append(recent, ts)
		}
	}
	recent = append(recent, now)
	m.crashes[slug] = recent
	count = len(recent)
	var hook func(string, int)
	if count >= thresh && !m.circuitOpen[slug] {
		m.circuitOpen[slug] = true
		tripped = true
		hook = m.onCircuitTripped
	}
	m.mu.Unlock()

	if tripped {
		slog.Error("topic app crash-loop circuit breaker tripped", "slug", slug, "crashes", count, "window_sec", winSec)
		if hook != nil {
			go hook(slug, count)
		}
	}
	return tripped, count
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

// BlobDir returns the isolated per-topic Object/Blob Storage directory.
func (m *Manager) BlobDir(slug string) string {
	return filepath.Join(m.AppDir(slug), "blobs")
}

// PreviewDir returns the staging preview release directory for /apps/{slug}~preview/.
func (m *Manager) PreviewDir(slug string) string {
	return filepath.Join(m.AppDir(slug), "preview")
}

// HasPreview reports whether a compiled preview deployment currently exists for this topic.
func (m *Manager) HasPreview(slug string) bool {
	_, err := os.Stat(filepath.Join(m.PreviewDir(slug), "app.bin"))
	return err == nil
}

// SleepAll gracefully stops all currently running Topic App subprocesses to reclaim RAM (scale-to-zero).
func (m *Manager) SleepAll() int {
	m.mu.Lock()
	keys := make([]string, 0, len(m.procs))
	for k := range m.procs {
		keys = append(keys, k)
	}
	m.mu.Unlock()
	for _, k := range keys {
		m.Stop(k)
	}
	return len(keys)
}

// LogFile returns the runtime stdout/stderr log path for a topic subprocess.
func (m *Manager) LogFile(slug string) string {
	return filepath.Join(m.AppDir(slug), "runtime.log")
}

// Status returns live process telemetry (running/sleeping, PID, RSS memory, uptime, cold-start count, circuit state).
func (m *Manager) Status(slug string) ProcessStats {
	m.mu.Lock()
	p, ok := m.procs[slug]
	starts := m.coldStarts[slug]
	open := m.circuitOpen[slug]
	crashCnt := len(m.crashes[slug])
	m.mu.Unlock()

	memLimit := "128MiB"
	if m.cfg != nil && m.cfg.AppMemLimit != "" {
		memLimit = m.cfg.AppMemLimit
	}

	if !ok {
		return ProcessStats{
			Running:     false,
			MemLimit:    memLimit,
			ColdStarts:  starts,
			CrashCount:  crashCnt,
			CircuitOpen: open,
		}
	}
	select {
	case <-p.done:
		return ProcessStats{
			Running:     false,
			MemLimit:    memLimit,
			ColdStarts:  starts,
			CrashCount:  crashCnt,
			CircuitOpen: open,
		}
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
		MemLimit:      memLimit,
		ColdStarts:    starts,
		CrashCount:    crashCnt,
		CircuitOpen:   open,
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
	if m.circuitOpen[topic.Slug] {
		m.mu.Unlock()
		return "", ErrCircuitOpen
	}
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
	// STRICT SECRET ISOLATION + HARD MEMORY GUARDRAIL (GOMEMLIMIT):
	// Child apps NEVER inherit host LLM keys or master DB credentials.
	rp := m.currentParams()
	memLimit := rp.AppMemLimit
	if memLimit == "" {
		memLimit = "128MiB"
	}
	blobDir := m.BlobDir(topic.Slug)
	_ = os.MkdirAll(blobDir, 0o755)
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"GOMEMLIMIT=" + memLimit,
		"APP_PG_MAX_CONNS=" + strconv.Itoa(rp.AppPGMaxConns),
		"APP_MAX_BLOB_MB=" + strconv.Itoa(rp.MaxBlobMB),
		"APP_SOCKET=" + sockPath,
		"APP_BASE_PATH=/apps/" + topic.Slug,
		"APP_DATABASE_URL=" + creds.DSN,
		"APP_BLOB_DIR=" + blobDir,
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
		waitErr := cmd.Wait()
		if logFile != nil {
			_ = logFile.Close()
		}
		close(proc.done)
		m.mu.Lock()
		wasStopping := m.stopping[topic.Slug]
		if cur, ok := m.procs[topic.Slug]; ok && cur == proc {
			delete(m.procs, topic.Slug)
		}
		m.mu.Unlock()
		if !wasStopping && waitErr != nil {
			m.recordUnexpectedExit(topic.Slug)
		}
	}()

	if err := WaitForSocketHealth(ctx, sockPath, proc.done, 5*time.Second); err != nil {
		_ = cmd.Process.Kill()
		m.recordUnexpectedExit(topic.Slug)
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
		m.stopping[slug] = true
		delete(m.procs, slug)
	}
	m.mu.Unlock()

	if !ok {
		return
	}
	defer func() {
		m.mu.Lock()
		delete(m.stopping, slug)
		m.mu.Unlock()
	}()

	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		_ = p.cmd.Process.Kill()
	}
	_ = os.Remove(p.socketPath)
}

// Restart stops any running instance, resets any tripped crash-loop circuit breaker, and wakes the new release.
func (m *Manager) Restart(ctx context.Context, topic *db.Topic) error {
	m.Stop(topic.Slug)
	m.ResetCircuit(topic.Slug)
	_, err := m.EnsureRunning(ctx, topic)
	return err
}

// StopPreview shuts down any running preview subprocess for a topic.
func (m *Manager) StopPreview(slug string) {
	m.Stop(slug + "~preview")
}

// EnsurePreviewRunning wakes the topic's staging preview binary (/apps/{slug}~preview/) over a Unix socket.
func (m *Manager) EnsurePreviewRunning(ctx context.Context, topic *db.Topic) (string, error) {
	key := topic.Slug + "~preview"
	lock := m.slugLock(key)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	if p, ok := m.procs[key]; ok {
		select {
		case <-p.done:
			delete(m.procs, key)
		default:
			p.lastUsed = time.Now()
			sock := p.socketPath
			m.mu.Unlock()
			return sock, nil
		}
	}
	m.mu.Unlock()

	binPath := filepath.Join(m.PreviewDir(topic.Slug), "app.bin")
	if _, err := os.Stat(binPath); err != nil {
		return "", fmt.Errorf("preview binary not found for %q: %w", topic.Slug, err)
	}
	creds, err := m.store.ProvisionTopicDB(ctx, topic)
	if err != nil {
		return "", fmt.Errorf("provision topic db: %w", err)
	}

	sockPath := filepath.Join(m.cfg.SocketDir, key+".sock")
	_ = os.Remove(sockPath)
	token := newToken()
	blobDir := m.BlobDir(topic.Slug)
	_ = os.MkdirAll(blobDir, 0o755)

	memLimit := m.cfg.AppMemLimit
	if memLimit == "" {
		memLimit = "128MiB"
	}

	cmd := exec.Command(binPath)
	cmd.Dir = filepath.Dir(binPath)
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.TempDir(),
		"GOMEMLIMIT=" + memLimit,
		"APP_SOCKET=" + sockPath,
		"APP_BASE_PATH=/apps/" + key,
		"APP_DATABASE_URL=" + creds.DSN,
		"APP_BLOB_DIR=" + blobDir,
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
		return "", err
	}

	now := time.Now()
	proc := &managedProc{
		slug:       key,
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
		if cur, ok := m.procs[key]; ok && cur == proc {
			delete(m.procs, key)
		}
		m.mu.Unlock()
	}()

	if err := WaitForSocketHealth(ctx, sockPath, proc.done, 5*time.Second); err != nil {
		_ = cmd.Process.Kill()
		return "", err
	}
	m.mu.Lock()
	m.procs[key] = proc
	m.mu.Unlock()
	return sockPath, nil
}

// ServePreviewSubPath reverse-proxies /apps/{slug}~preview/... to the staging preview subprocess with Path-Scoped CSP.
func (m *Manager) ServePreviewSubPath(w http.ResponseWriter, r *http.Request, topic *db.Topic) {
	prefix := "/apps/" + topic.Slug + "~preview"
	if r.URL.Path == prefix {
		http.Redirect(w, r, prefix+"/", http.StatusTemporaryRedirect)
		return
	}
	sock, err := m.EnsurePreviewRunning(r.Context(), topic)
	if err != nil {
		http.Error(w, "Preview unavailable: "+err.Error(), http.StatusBadGateway)
		return
	}
	origin := requestOrigin(r)
	appOriginPrefix := origin + prefix + "/"
	csp := fmt.Sprintf(
		"default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src %s; form-action %s; frame-ancestors 'self'",
		appOriginPrefix, appOriginPrefix,
	)
	targetURL, _ := url.Parse("http://unix")
	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	proxy.FlushInterval = -1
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
	http.StripPrefix(prefix, proxy).ServeHTTP(w, r)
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
			idleDur := time.Duration(m.currentParams().AppIdleTimeoutMin) * time.Minute
			if idleDur <= 0 {
				idleDur = 10 * time.Minute
			}
			cutoff := time.Now().Add(-idleDur)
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
		if errors.Is(err, ErrCircuitOpen) {
			payload, _ := json.Marshal(map[string]string{
				"type":  "kuroko:fix_error",
				"slug":  topic.Slug,
				"error": "Crash-loop circuit breaker tripped (3+ crashes in 60s). Please inspect runtime.log and fix the startup/crash bug.",
				"stack": "",
			})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><link rel="stylesheet" href="/assets/appkit.css"></head><body class="appkit-body"><div class="appkit-container"><div class="appkit-card" style="border-color:#fca5a5;background:#fef2f2;margin-top:2rem;"><h2 style="margin:0 0 0.5rem;color:#991b1b;">Crash-Loop Protection Active</h2><p style="color:#7f1d1d;margin:0 0 1rem;"><strong>%s</strong> crashed 3 times within 60 seconds and was automatically paused to protect your server.</p><button class="appkit-btn appkit-btn-primary" onclick='window.parent.postMessage(%s, "*")'>Ask AI to Diagnose &amp; Fix</button></div></div></body></html>`,
				html.EscapeString(topic.Title), string(payload))
			return
		}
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
