package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kevindiu/kurokoAI/internal/builder"
	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/harness"
	"github.com/kevindiu/kurokoAI/internal/llm"
	mcpclient "github.com/kevindiu/kurokoAI/internal/mcp"
	"github.com/kevindiu/kurokoAI/internal/notify"
	appruntime "github.com/kevindiu/kurokoAI/internal/runtime"
	"github.com/kevindiu/kurokoAI/internal/scheduler"
	"github.com/kevindiu/kurokoAI/web"
)

// Server wires together the Main Shell UI, REST API, AG-UI SSE stream,
// shared /assets/* for generated Topic Apps, and the /apps/{slug}/ reverse proxy.
type Server struct {
	cfg           *config.Config
	store         *db.Store
	llmRouter     *llm.Router
	harness       *harness.Harness
	builder       *builder.Builder
	runtime       *appruntime.Manager
	mcp           *mcpclient.Manager
	scheduler     *scheduler.Scheduler
	notifier      *notify.Dispatcher
	aiLimiter     *SlidingRateLimiter
	notifyLimiter *SlidingRateLimiter
	mux           *http.ServeMux
	sessionKey    []byte
	bgWG          sync.WaitGroup
}

func New(
	cfg *config.Config,
	store *db.Store,
	llmRouter *llm.Router,
	h *harness.Harness,
	appBuilder *builder.Builder,
	rt *appruntime.Manager,
	mcpMgr *mcpclient.Manager,
	sched *scheduler.Scheduler,
	notifier *notify.Dispatcher,
) *Server {
	rp := llmRouter.Settings().Runtime
	aiLimit := rp.AIRPCRateLimitPerMin
	if aiLimit <= 0 {
		aiLimit = 20
	}
	notifyLimit := rp.NotifyRateLimitPerMin
	if notifyLimit <= 0 {
		notifyLimit = 10
	}
	key := sha256.Sum256([]byte("kuroko-session:" + cfg.Password + ":" + cfg.DatabaseURL))
	s := &Server{
		cfg:           cfg,
		store:         store,
		llmRouter:     llmRouter,
		harness:       h,
		builder:       appBuilder,
		runtime:       rt,
		mcp:           mcpMgr,
		scheduler:     sched,
		notifier:      notifier,
		aiLimiter:     NewSlidingRateLimiter(aiLimit, time.Minute),
		notifyLimiter: NewSlidingRateLimiter(notifyLimit, time.Minute),
		mux:           http.NewServeMux(),
		sessionKey:    key[:],
	}
	s.registerRoutes()
	s.registerPlatformRoutes()
	s.registerPaaSRoutes()
	s.registerHarnessFeatureRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) runBG(fn func()) {
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		fn()
	}()
}

// WaitBackground waits for in-flight background tasks (audit logs, webhook/event-bus deliveries) up to timeout.
func (s *Server) WaitBackground(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		slog.Warn("timed out waiting for background server tasks on shutdown")
	}
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// requireLoopback restricts /internal/* RPC endpoints strictly to direct loopback connections
// from local Topic App subprocesses (blocking external clients and reverse-proxied requests).
func requireLoopback(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "internal endpoint rejects proxied requests"})
			return
		}
		host := r.RemoteAddr
		if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			host = h
		}
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "internal endpoint restricted to loopback"})
			return
		}
		next(w, r)
	}
}

func (s *Server) registerRoutes() {
	// 1. Shared offline assets for all generated Go Topic Apps (/assets/datastar.js, /assets/appkit.css)
	assetsFS, _ := fs.Sub(web.AssetsFS, "assets")
	s.mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assetsFS))))

	// 2. Internal callback for Topic App -> Harness live state sync (loopback-only)
	s.mux.HandleFunc("POST /internal/app-event", requireLoopback(s.handleInternalAppEvent))

	// 3. Health & Auth endpoints
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	// 4. Protected Harness API & AG-UI Stream
	s.mux.Handle("POST /api/ag-ui/chat", s.requireAuth(http.HandlerFunc(s.handleAGUIChat)))
	s.mux.Handle("POST /api/ag-ui/approve", s.requireAuth(http.HandlerFunc(s.handleAGUIApprove)))

	s.mux.Handle("GET /api/topics", s.requireAuth(http.HandlerFunc(s.handleListTopics)))
	s.mux.Handle("POST /api/topics", s.requireAuth(http.HandlerFunc(s.handleCreateTopic)))
	s.mux.Handle("GET /api/topics/{id}", s.requireAuth(http.HandlerFunc(s.handleGetTopic)))
	s.mux.Handle("PATCH /api/topics/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateTopic)))
	s.mux.Handle("DELETE /api/topics/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteTopic)))
	s.mux.Handle("POST /api/topics/{id}/merge", s.requireAuth(http.HandlerFunc(s.handleMergeTopic)))
	s.mux.Handle("POST /api/topics/{id}/split", s.requireAuth(http.HandlerFunc(s.handleSplitTopic)))
	s.mux.Handle("POST /api/topics/{id}/files", s.requireAuth(http.HandlerFunc(s.handleUploadTopicFile)))
	s.mux.Handle("POST /api/topics/{id}/app/build", s.requireAuth(http.HandlerFunc(s.handleBuildTopicApp)))
	s.mux.Handle("POST /api/topics/{id}/app/rollback", s.requireAuth(http.HandlerFunc(s.handleRollbackTopicApp)))
	s.mux.Handle("GET /api/topics/{id}/app/source", s.requireAuth(http.HandlerFunc(s.handleGetAppSource)))

	s.mux.Handle("GET /api/settings", s.requireAuth(http.HandlerFunc(s.handleGetSettings)))
	s.mux.Handle("PUT /api/settings", s.requireAuth(http.HandlerFunc(s.handlePutSettings)))
	s.mux.Handle("POST /api/settings/reset-defaults", s.requireAuth(http.HandlerFunc(s.handleResetSettingsDefaults)))
	s.mux.Handle("POST /api/settings/test-provider", s.requireAuth(http.HandlerFunc(s.handleTestProvider)))

	s.mux.Handle("GET /api/mcp", s.requireAuth(http.HandlerFunc(s.handleListMCP)))
	s.mux.Handle("POST /api/mcp", s.requireAuth(http.HandlerFunc(s.handleUpsertMCP)))
	s.mux.Handle("DELETE /api/mcp/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteMCP)))

	// 5. Dynamic Sub-Path Reverse Proxy for Topic Web Apps: /apps/{slug} and /apps/{slug}/...
	s.mux.HandleFunc("/apps/{slug}", s.handleTopicAppProxy)
	s.mux.HandleFunc("/apps/{slug}/{rest...}", s.handleTopicAppProxy)

	// 6. Embedded React 19 Main Shell UI (SPA fallback)
	s.mux.HandleFunc("/", s.handleSPA)
}

// --- Auth ---

func (s *Server) isAuthenticated(r *http.Request) bool {
	if s.cfg.Password == "" {
		return true
	}
	c, err := r.Cookie("kuroko_session")
	if err != nil {
		return false
	}
	expected := s.signToken("authenticated")
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(expected)) == 1
}

func (s *Server) signToken(val string) string {
	mac := hmac.New(sha256.New, s.sessionKey)
	mac.Write([]byte(val))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reject mutating API calls missing the Shell client header (CSRF + same-origin sub-path guard)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Kuroko-Client") != "shell" {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "missing shell client header"})
				return
			}
		}
		if !s.isAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "authentication required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"version":    config.Version,
		"commit":     config.Commit,
		"build_date": config.BuildDate,
		"pgvector":   s.store.HasVector(),
		"timestamp":  time.Now().UTC(),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"password_enabled": s.cfg.Password != "",
		"authenticated":    s.isAuthenticated(r),
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Password == "" {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(body.Password), []byte(s.cfg.Password)) != 1 {
		s.audit(r, nil, "owner", "auth.login_failed", "shell", "incorrect password")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "incorrect password"})
		return
	}
	s.audit(r, nil, "owner", "auth.login_success", "shell", "signed in")
	http.SetCookie(w, &http.Cookie{
		Name:     "kuroko_session",
		Value:    s.signToken("authenticated"),
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400 * 30,
	})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     "kuroko_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS(r),
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

// --- AG-UI SSE Chat ---

func (s *Server) handleAGUIChat(w http.ResponseWriter, r *http.Request) {
	var req harness.ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json payload"})
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "SSE streaming unsupported"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	var emitMu sync.Mutex
	closed := false
	emit := func(ev harness.AGUIEvent) {
		raw, err := json.Marshal(ev)
		if err != nil {
			return
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		if closed {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, raw)
		flusher.Flush()
	}

	if err := s.harness.RunTurn(r.Context(), req, emit); err != nil {
		if errors.Is(err, context.Canceled) {
			slog.Info("harness turn cancelled by client")
		} else {
			slog.Warn("harness turn error", "err", err)
			emit(harness.AGUIEvent{
				Type:    "error",
				Payload: map[string]string{"message": err.Error()},
			})
		}
	}
	emitMu.Lock()
	closed = true
	emitMu.Unlock()
}

func (s *Server) handleAGUIApprove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ApprovalID string `json:"approval_id"`
		Approved   bool   `json:"approved"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ApprovalID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "approval_id required"})
		return
	}
	resolved := s.harness.ResolveApproval(body.ApprovalID, body.Approved)
	act := "mcp.denied"
	if body.Approved {
		act = "mcp.approved"
	}
	s.audit(r, nil, "owner", act, body.ApprovalID, fmt.Sprintf("resolved=%v", resolved))
	writeJSON(w, http.StatusOK, map[string]any{"resolved": resolved})
}

// --- Topics CRUD & App Actions ---

func (s *Server) handleListTopics(w http.ResponseWriter, r *http.Request) {
	includeArchived := r.URL.Query().Get("archived") == "true"
	topics, err := s.store.ListTopics(r.Context(), includeArchived)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"topics": topics})
}

func (s *Server) handleCreateTopic(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title   string `json:"title"`
		Slug    string `json:"slug"`
		Icon    string `json:"icon"`
		Summary string `json:"summary"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}
	if strings.TrimSpace(body.Title) == "" {
		body.Title = "New Topic"
	}
	t, err := s.store.CreateTopic(r.Context(), body.Title, body.Slug, body.Icon, body.Summary)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"topic": t})
}

func (s *Server) handleGetTopic(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	t, err := s.store.GetTopicByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "topic not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	messages, _ := s.store.ListMessages(r.Context(), id, 200)
	versions, _ := s.store.ListAppVersions(r.Context(), id)
	type versionView struct {
		db.AppVersion
		HasDBBackup bool `json:"has_db_backup"`
	}
	verViews := make([]versionView, len(versions))
	for i, v := range versions {
		verViews[i] = versionView{
			AppVersion:  v,
			HasDBBackup: s.builder.HasDBBackup(t.Slug, v.Version),
		}
	}
	files, _ := s.store.ListTopicFiles(r.Context(), id)
	var tables []db.TableSchema
	if t.AppDBName != "" {
		tables, _ = s.store.InspectTopicDB(r.Context(), t.AppDBName)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"topic":       t,
		"messages":    messages,
		"versions":    verViews,
		"files":       files,
		"tables":      tables,
		"has_preview": s.runtime.HasPreview(t.Slug),
	})
}

func (s *Server) handleUpdateTopic(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	var body struct {
		Title         *string `json:"title"`
		Icon          *string `json:"icon"`
		Summary       *string `json:"summary"`
		Pinned        *bool   `json:"pinned"`
		Archived      *bool   `json:"archived"`
		AppVisibility *string `json:"app_visibility"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	t, err := s.store.UpdateTopicMeta(r.Context(), id, body.Title, body.Icon, body.Summary, body.Pinned, body.Archived, body.AppVisibility)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if body.AppVisibility != nil {
		s.audit(r, &id, "owner", "topic.visibility_changed", t.Slug, "visibility="+*body.AppVisibility)
	}
	writeJSON(w, http.StatusOK, map[string]any{"topic": t})
}

func (s *Server) handleDeleteTopic(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	t, err := s.store.GetTopicByID(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "topic not found"})
		return
	}
	s.runtime.Stop(t.Slug)
	if t.AppDBName != "" || t.AppDBRole != "" {
		if dropErr := s.store.DropTopicDB(r.Context(), t.AppDBName, t.AppDBRole); dropErr != nil {
			slog.Warn("failed to drop topic db on delete", "db", t.AppDBName, "err", dropErr)
		}
	}
	_ = os.RemoveAll(s.runtime.AppDir(t.Slug))
	_ = os.RemoveAll(filepath.Join(s.cfg.DataDir, "topics", t.ID.String()))
	if err := s.store.DeleteTopic(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.audit(r, nil, "owner", "topic.deleted", t.Slug, "dropped isolated DB and files")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleMergeTopic(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid target topic id"})
		return
	}
	var body struct {
		SourceTopicID string `json:"source_topic_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	sourceID, err := uuid.Parse(body.SourceTopicID)
	if err != nil || sourceID == targetID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid source topic id"})
		return
	}
	if src, err := s.store.GetTopicByID(r.Context(), sourceID); err == nil {
		s.runtime.Stop(src.Slug)
		if src.AppDBName != "" || src.AppDBRole != "" {
			_ = s.store.DropTopicDB(r.Context(), src.AppDBName, src.AppDBRole)
		}
	}
	if err := s.store.MergeTopics(r.Context(), sourceID, targetID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"merged": true})
}

func (s *Server) handleSplitTopic(w http.ResponseWriter, r *http.Request) {
	sourceID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid source topic id"})
		return
	}
	var body struct {
		FromMessageID string `json:"from_message_id"`
		Title         string `json:"title"`
		Slug          string `json:"slug"`
		Icon          string `json:"icon"`
		Summary       string `json:"summary"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	msgID, err := uuid.Parse(body.FromMessageID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "valid from_message_id required"})
		return
	}
	newTopic, err := s.store.SplitTopic(r.Context(), sourceID, msgID, body.Title, body.Slug, body.Icon, body.Summary)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"topic": newTopic})
}

func (s *Server) handleUploadTopicFile(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	if err := r.ParseMultipartForm(20 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file too large or invalid form"})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing file field"})
		return
	}
	defer file.Close()

	dir := filepath.Join(s.cfg.DataDir, "topics", id.String(), "files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	safeName := filepath.Base(header.Filename)
	diskPath := filepath.Join(dir, uuid.New().String()[:8]+"-"+safeName)
	dst, err := os.Create(diskPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	n, err := io.Copy(dst, file)
	_ = dst.Close()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	mimeType := header.Header.Get("Content-Type")
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	// Extract short text preview for CSV/JSON/Markdown/text files so AI can immediately build apps from them
	summary := "Uploaded file ready for analysis."
	if strings.HasPrefix(mimeType, "text/") || strings.HasSuffix(strings.ToLower(safeName), ".csv") || strings.HasSuffix(strings.ToLower(safeName), ".json") || strings.HasSuffix(strings.ToLower(safeName), ".md") {
		if raw, err := os.ReadFile(diskPath); err == nil {
			preview := string(raw)
			if len(preview) > 1200 {
				preview = preview[:1200] + "..."
			}
			summary = "Preview:\n" + preview
		}
	}

	rec := &db.TopicFile{
		TopicID:   id,
		Filename:  safeName,
		MimeType:  mimeType,
		SizeBytes: n,
		DiskPath:  diskPath,
		Summary:   summary,
	}
	if err := s.store.AddTopicFile(r.Context(), rec); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"file": rec})
}

func (s *Server) handleBuildTopicApp(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	t, err := s.store.GetTopicByID(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "topic not found"})
		return
	}
	var body struct {
		Spec      string `json:"spec"`
		Changelog string `json:"changelog"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Spec) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "spec is required"})
		return
	}
	res, err := s.builder.BuildApp(r.Context(), t, body.Spec, body.Changelog, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	fresh, _ := s.store.GetTopicByID(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"result": res, "topic": fresh})
}

func (s *Server) handleRollbackTopicApp(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	t, err := s.store.GetTopicByID(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "topic not found"})
		return
	}
	var body struct {
		Version   int  `json:"version"`
		RestoreDB bool `json:"restore_db"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Version <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "valid version required"})
		return
	}
	if err := s.builder.RollbackApp(r.Context(), t, body.Version, body.RestoreDB); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	fresh, _ := s.store.GetTopicByID(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"topic": fresh})
}

func (s *Server) handleGetAppSource(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	t, err := s.store.GetTopicByID(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "topic not found"})
		return
	}
	src, err := s.builder.ReadCurrentSource(t.Slug)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "source not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": src, "version": t.AppVersion})
}

// --- Settings & Multi-Provider LLM ---

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings := s.llmRouter.Settings()
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings.Masked()})
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var incoming config.RuntimeSettings
	if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid settings json"})
		return
	}

	// Preserve existing secret API keys if UI sent back the masked placeholder
	existing := s.llmRouter.Settings()
	for i, p := range incoming.Providers {
		if strings.Contains(p.APIKey, "••••") {
			if prev, ok := existing.FindProvider(p.ID); ok {
				incoming.Providers[i].APIKey = prev.APIKey
			}
		}
	}

	incoming.Normalize(s.cfg)
	if err := s.store.SaveRuntimeSettings(r.Context(), incoming); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.applyRuntimeSettings(incoming)
	s.audit(r, nil, "owner", "settings.updated", "runtime", "updated provider, routing, or tuning parameters")
	writeJSON(w, http.StatusOK, map[string]any{"settings": incoming.Masked()})
}

func (s *Server) handleResetSettingsDefaults(w http.ResponseWriter, r *http.Request) {
	cur := s.llmRouter.Settings()
	cur.ContextBudgetTokens = 64000
	cur.AutoProposeApps = true
	cur.RequireMCPApproval = true
	cur.Harness = config.DefaultHarnessParams()
	cur.Topic = config.DefaultTopicParams()
	cur.Builder = config.DefaultBuilderParams(s.cfg.OfflineBuild)
	cur.Runtime = config.DefaultRuntimeParams(s.cfg)

	if err := s.store.SaveRuntimeSettings(r.Context(), cur); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.applyRuntimeSettings(cur)
	s.audit(r, nil, "owner", "settings.reset_defaults", "runtime", "restored all harness parameters to defaults")
	writeJSON(w, http.StatusOK, map[string]any{"settings": cur.Masked()})
}

func (s *Server) applyRuntimeSettings(settings config.RuntimeSettings) {
	s.llmRouter.UpdateSettings(settings)
	s.runtime.UpdateParams(settings.Runtime)
	s.aiLimiter.SetLimit(settings.Runtime.AIRPCRateLimitPerMin)
	s.notifyLimiter.SetLimit(settings.Runtime.NotifyRateLimitPerMin)
	if s.scheduler != nil {
		s.scheduler.SetJobTimeout(settings.Runtime.CronJobTimeoutSec)
	}
}

func (s *Server) handleTestProvider(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider config.ProviderConfig `json:"provider"`
		Model    string                `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if strings.Contains(body.Provider.APIKey, "••••") {
		if prev, ok := s.llmRouter.Settings().FindProvider(body.Provider.ID); ok {
			body.Provider.APIKey = prev.APIKey
		}
	}
	prov, err := llm.BuildProvider(body.Provider)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	model := body.Model
	if model == "" {
		model = body.Provider.DefaultModel
	}
	testCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := prov.Test(testCtx, model); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- MCP Servers ---

func (s *Server) handleListMCP(w http.ResponseWriter, r *http.Request) {
	servers, err := s.store.ListMCPServers(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"servers": servers,
		"tools":   s.mcp.ToolDefs(),
	})
}

func (s *Server) handleUpsertMCP(w http.ResponseWriter, r *http.Request) {
	var srv db.MCPServer
	if err := json.NewDecoder(r.Body).Decode(&srv); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if strings.TrimSpace(srv.Name) == "" || strings.TrimSpace(srv.CommandOrURL) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name and command_or_url are required"})
		return
	}
	if err := s.store.UpsertMCPServer(r.Context(), &srv); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if all, err := s.store.ListMCPServers(r.Context()); err == nil {
		s.mcp.Sync(r.Context(), all)
	}
	writeJSON(w, http.StatusOK, map[string]any{"server": srv, "tools": s.mcp.ToolDefs()})
}

func (s *Server) handleDeleteMCP(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid id"})
		return
	}
	if err := s.store.DeleteMCPServer(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if all, err := s.store.ListMCPServers(r.Context()); err == nil {
		s.mcp.Sync(r.Context(), all)
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// --- Internal App -> Harness Event Sync ---

func (s *Server) handleInternalAppEvent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Slug    string `json:"slug"`
		Summary string `json:"summary"`
		Payload any    `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !s.runtime.ValidateAppToken(body.Slug, r.Header.Get("X-App-Token")) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	t, err := s.store.GetTopicBySlug(r.Context(), body.Slug)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if body.Summary != "" {
		_, _ = s.store.AddMemory(r.Context(), t.ID, "app_event", body.Summary, nil)
	}
	w.WriteHeader(http.StatusAccepted)
}

// --- Sub-Path Topic Web App Proxy (/apps/{slug}/...) ---

func (s *Server) handleTopicAppProxy(w http.ResponseWriter, r *http.Request) {
	rawSlug := r.PathValue("slug")
	isPreview := strings.HasSuffix(rawSlug, "~preview")
	slug := strings.TrimSuffix(rawSlug, "~preview")

	t, err := s.store.GetTopicBySlug(r.Context(), slug)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	// Staging preview (/apps/{slug}~preview/) is owner-only
	if isPreview {
		if !s.isAuthenticated(r) {
			http.Error(w, "Sign in to kurokoAI to access staging preview deployments.", http.StatusUnauthorized)
			return
		}
		if !s.runtime.HasPreview(t.Slug) {
			http.NotFound(w, r)
			return
		}
		s.runtime.ServePreviewSubPath(w, r, t)
		return
	}

	// Enforce auth if KUROKO_PASSWORD is set (allow either logged-in owner OR valid share token when visibility == shared)
	if !s.isAuthenticated(r) {
		allowed := false
		if t.AppVisibility == "shared" && t.ShareToken != "" {
			if qTok := r.URL.Query().Get("share"); qTok != "" && subtle.ConstantTimeCompare([]byte(qTok), []byte(t.ShareToken)) == 1 {
				http.SetCookie(w, &http.Cookie{
					Name:     "kuroko_share_" + t.Slug,
					Value:    s.signToken("share:" + t.Slug + ":" + t.ShareToken),
					Path:     "/apps/" + t.Slug,
					HttpOnly: true,
					Secure:   isHTTPS(r),
					SameSite: http.SameSiteLaxMode,
					MaxAge:   86400 * 7,
				})
				allowed = true
			} else if c, err := r.Cookie("kuroko_share_" + t.Slug); err == nil {
				expected := s.signToken("share:" + t.Slug + ":" + t.ShareToken)
				if subtle.ConstantTimeCompare([]byte(c.Value), []byte(expected)) == 1 {
					allowed = true
				}
			}
		}
		if !allowed {
			http.Error(w, "This topic app is private. Sign in to kurokoAI or request a share link.", http.StatusUnauthorized)
			return
		}
	}

	if t.AppStatus != "ready" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><link rel="stylesheet" href="/assets/appkit.css"></head><body class="appkit-body"><div class="appkit-container"><div class="appkit-card" style="margin-top:3rem;text-align:center;"><h2>%s %s</h2><p style="color:#64748b;">This topic app is currently %s. Return to chat to generate or rebuild it.</p></div></div></body></html>`,
			t.Icon, t.Title, t.AppStatus)
		return
	}

	s.runtime.ServeSubPath(w, r, t)
}

// --- Embedded Main Shell SPA ---

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	distFS, err := fs.Sub(web.DistFS, "dist")
	if err != nil {
		http.Error(w, "UI bundle unavailable", http.StatusInternalServerError)
		return
	}
	cleanPath := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
	if cleanPath != "" && cleanPath != "." {
		if f, err := distFS.Open(cleanPath); err == nil {
			_ = f.Close()
			http.FileServer(http.FS(distFS)).ServeHTTP(w, r)
			return
		}
	}
	indexBytes, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		http.Error(w, "Run `cd web && npm run build` to build the UI", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexBytes)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
