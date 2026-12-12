package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/gitrepo"
	"github.com/kevindiu/kurokoAI/internal/harness"
	"github.com/kevindiu/kurokoAI/internal/llm"
)

func (s *Server) registerPlatformRoutes() {
	// Internal controlled AI & Notify RPCs for Topic Apps (loopback-only, rate-limited, zero API keys exposed)
	s.mux.HandleFunc("POST /internal/ai", requireLoopback(s.handleInternalAI))
	s.mux.HandleFunc("POST /internal/notify", requireLoopback(s.handleInternalNotify))

	// External Inbound Webhooks per Topic (/hooks/{slug}/{token})
	s.mux.HandleFunc("POST /hooks/{slug}/{token}", s.handleInboundWebhook)

	// Outbound Notification Channels & Security Audit Log
	s.mux.Handle("GET /api/notifications", s.requireAuth(http.HandlerFunc(s.handleListNotifications)))
	s.mux.Handle("POST /api/notifications", s.requireAuth(http.HandlerFunc(s.handleUpsertNotification)))
	s.mux.Handle("DELETE /api/notifications/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteNotification)))
	s.mux.Handle("POST /api/notifications/test", s.requireAuth(http.HandlerFunc(s.handleTestNotification)))
	s.mux.Handle("GET /api/audit", s.requireAuth(http.HandlerFunc(s.handleListAuditLogs)))

	// Per-Topic Cron Jobs
	s.mux.Handle("GET /api/topics/{id}/jobs", s.requireAuth(http.HandlerFunc(s.handleListTopicJobs)))
	s.mux.Handle("POST /api/topics/{id}/jobs", s.requireAuth(http.HandlerFunc(s.handleCreateTopicJob)))
	s.mux.Handle("PATCH /api/topics/{id}/jobs/{jobId}", s.requireAuth(http.HandlerFunc(s.handleUpdateTopicJob)))
	s.mux.Handle("DELETE /api/topics/{id}/jobs/{jobId}", s.requireAuth(http.HandlerFunc(s.handleDeleteTopicJob)))
	s.mux.Handle("POST /api/topics/{id}/jobs/{jobId}/run", s.requireAuth(http.HandlerFunc(s.handleRunTopicJobNow)))
	s.mux.Handle("GET /api/topics/{id}/jobs/{jobId}/runs", s.requireAuth(http.HandlerFunc(s.handleListJobRuns)))

	// Per-Topic Embedded Git Repository
	s.mux.Handle("GET /api/topics/{id}/git/log", s.requireAuth(http.HandlerFunc(s.handleGitLog)))
	s.mux.Handle("GET /api/topics/{id}/git/diff", s.requireAuth(http.HandlerFunc(s.handleGitDiff)))
	s.mux.Handle("GET /api/topics/{id}/git/archive", s.requireAuth(http.HandlerFunc(s.handleGitArchive)))

	// Per-Topic Runtime Observability & Live Log Tail
	s.mux.Handle("GET /api/topics/{id}/runtime/status", s.requireAuth(http.HandlerFunc(s.handleRuntimeStatus)))
	s.mux.Handle("GET /api/topics/{id}/runtime/logs", s.requireAuth(http.HandlerFunc(s.handleRuntimeLogsSSE)))
	s.mux.Handle("POST /api/topics/{id}/runtime/restart", s.requireAuth(http.HandlerFunc(s.handleRuntimeRestart)))
	s.mux.Handle("POST /api/topics/{id}/runtime/sleep", s.requireAuth(http.HandlerFunc(s.handleRuntimeSleep)))

	// Per-Topic Encrypted Secrets Vault
	s.mux.Handle("GET /api/topics/{id}/secrets", s.requireAuth(http.HandlerFunc(s.handleListTopicSecrets)))
	s.mux.Handle("POST /api/topics/{id}/secrets", s.requireAuth(http.HandlerFunc(s.handleUpsertTopicSecret)))
	s.mux.Handle("DELETE /api/topics/{id}/secrets/{key}", s.requireAuth(http.HandlerFunc(s.handleDeleteTopicSecret)))

	// Per-Topic Inbound Webhooks Management
	s.mux.Handle("GET /api/topics/{id}/webhooks", s.requireAuth(http.HandlerFunc(s.handleListTopicWebhooks)))
	s.mux.Handle("POST /api/topics/{id}/webhooks", s.requireAuth(http.HandlerFunc(s.handleCreateTopicWebhook)))
	s.mux.Handle("DELETE /api/topics/{id}/webhooks/{hookId}", s.requireAuth(http.HandlerFunc(s.handleDeleteTopicWebhook)))

	// Per-Topic SQL Playground & Data Export (CSV / JSON / SQL)
	s.mux.Handle("POST /api/topics/{id}/db/query", s.requireAuth(http.HandlerFunc(s.handleTopicDBQuery)))
	s.mux.Handle("GET /api/topics/{id}/db/export", s.requireAuth(http.HandlerFunc(s.handleTopicDBExport)))

	// Global / Per-Topic LLM Token & Cost Ledger
	s.mux.Handle("GET /api/usage", s.requireAuth(http.HandlerFunc(s.handleGetUsage)))
}

// --- Controlled App -> Harness AI RPC (POST /internal/ai) ---

func (s *Server) handleInternalAI(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Slug   string `json:"slug"`
		System string `json:"system"`
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if !s.runtime.ValidateAppToken(body.Slug, r.Header.Get("X-App-Token")) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized app token"})
		return
	}
	if !s.aiLimiter.Allow(body.Slug) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "rate limit exceeded (max 20 AI calls/min per app)"})
		return
	}
	if strings.TrimSpace(body.Prompt) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "prompt required"})
		return
	}
	ctx := r.Context()
	if t, err := s.store.GetTopicBySlug(ctx, body.Slug); err == nil {
		ctx = llm.WithTopicID(ctx, t.ID)
	}
	resp, err := s.llmRouter.Generate(ctx, llm.RoleFast, llm.Request{
		System:    body.System,
		Messages:  []llm.Message{{Role: "user", Content: body.Prompt}},
		MaxTokens: 2048,
	}, nil)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": resp.Text})
}

// --- Controlled App -> Harness Proactive Push RPC (POST /internal/notify) ---

func (s *Server) handleInternalNotify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Slug    string `json:"slug"`
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if !s.runtime.ValidateAppToken(body.Slug, r.Header.Get("X-App-Token")) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized app token"})
		return
	}
	if !s.notifyLimiter.Allow(body.Slug) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "rate limit exceeded (max 10 notifications/min per app)"})
		return
	}
	if s.notifier == nil {
		writeJSON(w, http.StatusOK, map[string]any{"delivered": 0})
		return
	}
	n, err := s.notifier.SendAll(r.Context(), body.Title, body.Message, "/apps/"+body.Slug+"/")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"delivered": n})
}

// --- Outbound Notification Channels & Audit Log APIs ---

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	channels, err := s.store.ListNotificationChannels(r.Context(), false)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

func (s *Server) handleUpsertNotification(w http.ResponseWriter, r *http.Request) {
	var ch db.NotificationChannel
	if err := json.NewDecoder(r.Body).Decode(&ch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if strings.TrimSpace(ch.Name) == "" || strings.TrimSpace(ch.Kind) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name and kind required"})
		return
	}
	if err := s.store.UpsertNotificationChannel(r.Context(), &ch); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.audit(r, nil, "owner", "notification.upserted", ch.Name, "kind="+ch.Kind)
	channels, _ := s.store.ListNotificationChannels(r.Context(), false)
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

func (s *Server) handleDeleteNotification(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid channel id"})
		return
	}
	if err := s.store.DeleteNotificationChannel(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.audit(r, nil, "owner", "notification.deleted", id.String(), "")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleTestNotification(w http.ResponseWriter, r *http.Request) {
	var ch db.NotificationChannel
	if err := json.NewDecoder(r.Body).Decode(&ch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	// Resolve masked tokens if testing an existing channel
	if prev, err := s.store.FindNotificationChannelByName(r.Context(), ch.Name); err == nil && prev != nil {
		for k, v := range ch.Config {
			if strings.Contains(v, "••••") {
				if oldVal, ok := prev.Config[k]; ok {
					ch.Config[k] = oldVal
				}
			}
		}
	}
	if err := s.notifier.SendChannel(r.Context(), ch, "kurokoAI Test Alert", "Your notification channel is connected and working!", ""); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if l := r.URL.Query().Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}
	var topicID *uuid.UUID
	if tid := r.URL.Query().Get("topic_id"); tid != "" {
		if parsed, err := uuid.Parse(tid); err == nil {
			topicID = &parsed
		}
	}
	logs, err := s.store.ListAuditLogs(r.Context(), topicID, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) audit(r *http.Request, topicID *uuid.UUID, actor, action, target, detail string) {
	if s.store == nil {
		return
	}
	ip := ""
	if r != nil {
		ip = r.Header.Get("X-Forwarded-For")
		if ip == "" {
			ip = r.RemoteAddr
		}
	}
	s.runBG(func() {
		_ = s.store.AddAuditLog(context.Background(), db.AuditLog{
			TopicID: topicID,
			Actor:   actor,
			Action:  action,
			Target:  target,
			Detail:  detail,
			IP:      ip,
		})
	})
}

// --- Inbound Webhooks (/hooks/{slug}/{token}) ---

func (s *Server) handleInboundWebhook(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	token := r.PathValue("token")
	t, err := s.store.GetTopicBySlug(r.Context(), slug)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "topic not found"})
		return
	}
	wh, err := s.store.FindWebhookByToken(r.Context(), t.ID, token)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid webhook token"})
		return
	}
	rawBody, _ := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	_ = s.store.MarkWebhookTriggered(r.Context(), wh.ID)
	s.audit(r, &t.ID, "webhook", "webhook.triggered", t.Slug+"/"+wh.Name, fmt.Sprintf("bytes=%d", len(rawBody)))

	if wh.ActionType == "app_webhook" {
		if t.AppStatus != "ready" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "topic app not ready"})
			return
		}
		status, out, err := s.runtime.CallEndpoint(r.Context(), t, http.MethodPost, wh.TargetPath, string(rawBody))
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
			return
		}
		_ = s.store.NotifyTopicDB(r.Context(), t.AppDBName, "app_updated", "inbound_webhook")
		writeJSON(w, status, map[string]any{"ok": status < 400, "response": out})
		return
	}

	// agent_prompt webhook: trigger the Topic's Agent asynchronously
	topicID := t.ID
	hookName := wh.Name
	instruction := wh.TargetPath
	payload := string(rawBody)
	s.runBG(func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		msg := fmt.Sprintf("[Inbound Webhook: %s]\nInstruction: %s\nPayload:\n%s", hookName, instruction, payload)
		_ = s.harness.RunTurn(bgCtx, harness.ChatRequest{TopicID: &topicID, Message: msg}, func(harness.AGUIEvent) {})
	})

	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "webhook": wh.Name})
}

// --- Cron Jobs API ---

func (s *Server) handleListTopicJobs(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	jobs, err := s.store.ListTopicJobs(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleCreateTopicJob(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return
	}
	var body struct {
		Name       string `json:"name"`
		CronExpr   string `json:"cron_expr"`
		ActionType string `json:"action_type"`
		Payload    string `json:"payload"`
		NotifyOn   string `json:"notify_on"`
		Enabled    *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if strings.TrimSpace(body.Name) == "" || strings.TrimSpace(body.CronExpr) == "" || strings.TrimSpace(body.Payload) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name, cron_expr, and payload are required"})
		return
	}
	var nextPtr *time.Time
	if s.scheduler != nil {
		next, err := s.scheduler.ValidateExpr(body.CronExpr)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		nextPtr = &next
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	job := &db.TopicJob{
		TopicID:    id,
		Name:       body.Name,
		CronExpr:   body.CronExpr,
		ActionType: body.ActionType,
		Payload:    body.Payload,
		NotifyOn:   body.NotifyOn,
		Enabled:    enabled,
		NextRunAt:  nextPtr,
	}
	if err := s.store.CreateTopicJob(r.Context(), job); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if s.scheduler != nil {
		_ = s.scheduler.Reload(r.Context())
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": job})
}

func (s *Server) handleUpdateTopicJob(w http.ResponseWriter, r *http.Request) {
	jobID, err := uuid.Parse(r.PathValue("jobId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid job id"})
		return
	}
	existing, err := s.store.GetTopicJob(r.Context(), jobID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "job not found"})
		return
	}
	var body struct {
		Name       *string `json:"name"`
		CronExpr   *string `json:"cron_expr"`
		ActionType *string `json:"action_type"`
		Payload    *string `json:"payload"`
		NotifyOn   *string `json:"notify_on"`
		Enabled    *bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if body.Name != nil && *body.Name != "" {
		existing.Name = *body.Name
	}
	if body.CronExpr != nil && *body.CronExpr != "" {
		if s.scheduler != nil {
			next, err := s.scheduler.ValidateExpr(*body.CronExpr)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			existing.NextRunAt = &next
		}
		existing.CronExpr = *body.CronExpr
	}
	if body.ActionType != nil && *body.ActionType != "" {
		existing.ActionType = *body.ActionType
	}
	if body.Payload != nil {
		existing.Payload = *body.Payload
	}
	if body.NotifyOn != nil {
		existing.NotifyOn = *body.NotifyOn
	}
	if body.Enabled != nil {
		existing.Enabled = *body.Enabled
	}
	if err := s.store.UpdateTopicJob(r.Context(), existing); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if s.scheduler != nil {
		_ = s.scheduler.Reload(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": existing})
}

func (s *Server) handleDeleteTopicJob(w http.ResponseWriter, r *http.Request) {
	jobID, err := uuid.Parse(r.PathValue("jobId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid job id"})
		return
	}
	if err := s.store.DeleteTopicJob(r.Context(), jobID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if s.scheduler != nil {
		_ = s.scheduler.Reload(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleRunTopicJobNow(w http.ResponseWriter, r *http.Request) {
	jobID, err := uuid.Parse(r.PathValue("jobId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid job id"})
		return
	}
	if s.scheduler == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "scheduler unavailable"})
		return
	}
	run, execErr := s.scheduler.ExecuteJob(r.Context(), jobID)
	resp := map[string]any{"run": run}
	if execErr != nil {
		resp["error"] = execErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListJobRuns(w http.ResponseWriter, r *http.Request) {
	jobID, err := uuid.Parse(r.PathValue("jobId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid job id"})
		return
	}
	runs, err := s.store.ListJobRuns(r.Context(), jobID, 25)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// --- Per-Topic Embedded Git ---

func (s *Server) handleGitLog(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	commits, err := gitrepo.Log(r.Context(), s.runtime.RepoDir(t.Slug), 30)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commits": commits})
}

func (s *Server) handleGitDiff(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	fromRef := r.URL.Query().Get("from")
	toRef := r.URL.Query().Get("to")
	diff, err := gitrepo.Diff(r.Context(), s.runtime.RepoDir(t.Slug), fromRef, toRef)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"diff": diff, "from": fromRef, "to": toRef})
}

func (s *Server) handleGitArchive(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-repo.zip"`, t.Slug))
	if err := gitrepo.ArchiveZip(r.Context(), s.runtime.RepoDir(t.Slug), t.Slug, w); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
	}
}

// --- Runtime Observability & Live Log Tail ---

func (s *Server) handleRuntimeStatus(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": s.runtime.Status(t.Slug)})
}

func (s *Server) handleRuntimeLogsSSE(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "SSE unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	_ = s.runtime.StreamLogs(r.Context(), t.Slug, func(chunk string) {
		raw, _ := json.Marshal(map[string]string{"chunk": chunk})
		_, _ = fmt.Fprintf(w, "event: log\ndata: %s\n\n", raw)
		flusher.Flush()
	})
}

func (s *Server) handleRuntimeRestart(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	if err := s.runtime.Restart(r.Context(), t); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": s.runtime.Status(t.Slug)})
}

func (s *Server) handleRuntimeSleep(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	s.runtime.Stop(t.Slug)
	writeJSON(w, http.StatusOK, map[string]any{"status": s.runtime.Status(t.Slug)})
}

// --- Per-Topic Encrypted Secrets Vault ---

func (s *Server) handleListTopicSecrets(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	secrets, err := s.store.ListTopicSecrets(r.Context(), t.ID, false)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": secrets})
}

func (s *Server) handleUpsertTopicSecret(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Key) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "key and value required"})
		return
	}
	if err := s.store.UpsertTopicSecret(r.Context(), t.ID, body.Key, body.Value); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	// Stop running app so next request reloads the new SECRET_<KEY> cleanly
	s.runtime.Stop(t.Slug)
	s.audit(r, &t.ID, "owner", "secret.upserted", t.Slug, "key="+body.Key)
	secrets, _ := s.store.ListTopicSecrets(r.Context(), t.ID, false)
	writeJSON(w, http.StatusOK, map[string]any{"secrets": secrets})
}

func (s *Server) handleDeleteTopicSecret(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	key := r.PathValue("key")
	if err := s.store.DeleteTopicSecret(r.Context(), t.ID, key); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.runtime.Stop(t.Slug)
	s.audit(r, &t.ID, "owner", "secret.deleted", t.Slug, "key="+key)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// --- Per-Topic Webhooks Management ---

func (s *Server) handleListTopicWebhooks(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	hooks, err := s.store.ListTopicWebhooks(r.Context(), t.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": hooks})
}

func (s *Server) handleCreateTopicWebhook(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Name       string `json:"name"`
		ActionType string `json:"action_type"`
		TargetPath string `json:"target_path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name required"})
		return
	}
	wh, err := s.store.CreateTopicWebhook(r.Context(), t.ID, body.Name, body.ActionType, body.TargetPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"webhook": wh})
}

func (s *Server) handleDeleteTopicWebhook(w http.ResponseWriter, r *http.Request) {
	hookID, err := uuid.Parse(r.PathValue("hookId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid webhook id"})
		return
	}
	if err := s.store.DeleteTopicWebhook(r.Context(), hookID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// --- SQL Playground & Export ---

func (s *Server) handleTopicDBQuery(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	var body struct {
		SQL        string `json:"sql"`
		AllowWrite bool   `json:"allow_write"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.SQL) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "sql query required"})
		return
	}
	rp := s.llmRouter.Settings().Runtime
	cols, rows, affected, err := s.store.ExecuteTopicDBSQLWithLimits(r.Context(), t.AppDBName, body.SQL, body.AllowWrite, rp.SQLQueryTimeoutSec, rp.SQLMaxRows)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if body.AllowWrite {
		_ = s.store.NotifyTopicDB(r.Context(), t.AppDBName, "app_updated", "sql_playground")
		qPreview := body.SQL
		if len(qPreview) > 200 {
			qPreview = qPreview[:200] + "..."
		}
		s.audit(r, &t.ID, "owner", "db.sql_write", t.AppDBName, qPreview)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"columns":       cols,
		"rows":          rows,
		"rows_affected": affected,
	})
}

func (s *Server) handleTopicDBExport(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	if t.AppDBName == "" {
		http.Error(w, "topic has no database yet", http.StatusNotFound)
		return
	}
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		format = "json"
	}
	schema := r.URL.Query().Get("schema")
	table := r.URL.Query().Get("table")

	switch format {
	case "sql":
		pgDump, err := exec.LookPath("pg_dump")
		if err != nil {
			http.Error(w, "pg_dump unavailable on host", http.StatusServiceUnavailable)
			return
		}
		dsn, err := s.store.AdminDSNForTopic(t.AppDBName)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/sql; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.sql"`, t.Slug))
		cmd := exec.CommandContext(r.Context(), pgDump, "--no-owner", "--no-privileges", dsn)
		cmd.Stdout = w
		_ = cmd.Run()
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, t.Slug))
		_ = s.store.ExportTopicData(r.Context(), t.AppDBName, "csv", schema, table, w)
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.json"`, t.Slug))
		_ = s.store.ExportTopicData(r.Context(), t.AppDBName, "json", schema, table, w)
	}
}

// --- Token & Cost Usage Ledger ---

func (s *Server) handleGetUsage(w http.ResponseWriter, r *http.Request) {
	days := 30
	if d := r.URL.Query().Get("days"); d != "" {
		if n, err := strconv.Atoi(d); err == nil && n > 0 && n <= 365 {
			days = n
		}
	}
	var topicID *uuid.UUID
	if tid := r.URL.Query().Get("topic_id"); tid != "" {
		if parsed, err := uuid.Parse(tid); err == nil {
			topicID = &parsed
		}
	}
	sum, err := s.store.GetUsageSummary(r.Context(), topicID, days)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"usage": sum, "days": days})
}

func (s *Server) loadTopicParam(w http.ResponseWriter, r *http.Request) (*db.Topic, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid topic id"})
		return nil, false
	}
	t, err := s.store.GetTopicByID(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "topic not found"})
		return nil, false
	}
	return t, true
}
