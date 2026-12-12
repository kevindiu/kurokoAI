package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/harness"
	appruntime "github.com/kevindiu/kurokoAI/internal/runtime"
	"github.com/kevindiu/kurokoAI/pkg/appkit"
)

func (s *Server) registerPaaSRoutes() {
	// Internal Cross-Topic Event Bus RPC (loopback-only: POST /internal/event)
	s.mux.HandleFunc("POST /internal/event", requireLoopback(s.handleInternalEvent))

	// Fleet Control Plane Dashboard
	s.mux.Handle("GET /api/fleet", s.requireAuth(http.HandlerFunc(s.handleGetFleet)))
	s.mux.Handle("POST /api/fleet/sleep-all", s.requireAuth(http.HandlerFunc(s.handleFleetSleepAll)))

	// Per-Topic Object / Blob Storage
	s.mux.Handle("GET /api/topics/{id}/blobs", s.requireAuth(http.HandlerFunc(s.handleListTopicBlobs)))
	s.mux.Handle("DELETE /api/topics/{id}/blobs/{blobId}", s.requireAuth(http.HandlerFunc(s.handleDeleteTopicBlob)))

	// Direct Go Code IDE + Staging Preview Deployments (/apps/{slug}~preview/)
	s.mux.Handle("POST /api/topics/{id}/app/source", s.requireAuth(http.HandlerFunc(s.handleSaveAndBuildSource)))
	s.mux.Handle("POST /api/topics/{id}/app/preview/promote", s.requireAuth(http.HandlerFunc(s.handlePromotePreview)))
	s.mux.Handle("DELETE /api/topics/{id}/app/preview", s.requireAuth(http.HandlerFunc(s.handleDiscardPreview)))

	// Cross-Topic Event Bus Subscriptions & Events
	s.mux.Handle("GET /api/topics/{id}/subscriptions", s.requireAuth(http.HandlerFunc(s.handleListSubscriptions)))
	s.mux.Handle("POST /api/topics/{id}/subscriptions", s.requireAuth(http.HandlerFunc(s.handleCreateSubscription)))
	s.mux.Handle("DELETE /api/topics/{id}/subscriptions/{subId}", s.requireAuth(http.HandlerFunc(s.handleDeleteSubscription)))
	s.mux.Handle("GET /api/topics/{id}/events", s.requireAuth(http.HandlerFunc(s.handleListTopicEvents)))
	s.mux.Handle("POST /api/topics/{id}/events/publish", s.requireAuth(http.HandlerFunc(s.handleManualPublishEvent)))
}

// --- 1. Fleet Overview Dashboard (PaaS Control Plane) ---

type fleetAppItem struct {
	Topic           db.Topic                `json:"topic"`
	Runtime         appruntime.ProcessStats `json:"runtime"`
	HasPreview      bool                    `json:"has_preview"`
	DBSizeBytes     int64                   `json:"db_size_bytes"`
	BlobCount       int                     `json:"blob_count"`
	EnabledJobs     int                     `json:"enabled_jobs"`
	WebhookTriggers int64                   `json:"webhook_triggers"`
}

func (s *Server) handleGetFleet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	topics, err := s.store.ListTopics(ctx, false)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	dbSizes := s.store.DatabaseSizesBytes(ctx)
	jobCounts := s.store.TopicJobCounts(ctx)
	hookCounts := s.store.TopicWebhookTriggerCounts(ctx)
	usage, _ := s.store.GetUsageSummary(ctx, nil, 30)

	items := make([]fleetAppItem, 0, len(topics))
	var runningCount int
	var totalRAMKB int64
	var totalDBBytes int64
	var totalJobs int
	var totalHooks int64

	for _, t := range topics {
		st := s.runtime.Status(t.Slug)
		if st.Running {
			runningCount++
			totalRAMKB += st.RSSKB
		}
		var dbSz int64
		if t.AppDBName != "" {
			dbSz = dbSizes[t.AppDBName]
			totalDBBytes += dbSz
		}
		blobs, _ := appkit.ListBlobsInDir(s.runtime.BlobDir(t.Slug), "/apps/"+t.Slug)
		jc := jobCounts[t.ID]
		hc := hookCounts[t.ID]
		totalJobs += jc
		totalHooks += hc

		items = append(items, fleetAppItem{
			Topic:           t,
			Runtime:         st,
			HasPreview:      s.runtime.HasPreview(t.Slug),
			DBSizeBytes:     dbSz,
			BlobCount:       len(blobs),
			EnabledJobs:     jc,
			WebhookTriggers: hc,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary": map[string]any{
			"total_topics":       len(topics),
			"running_apps":       runningCount,
			"total_ram_kb":       totalRAMKB,
			"total_db_bytes":     totalDBBytes,
			"total_enabled_jobs": totalJobs,
			"total_webhooks":     totalHooks,
			"est_cost_30d_usd":   usage.TotalEstCostUSD,
			"tokens_30d":         usage.TotalPromptTokens + usage.TotalCompletionTokens,
		},
		"apps": items,
	})
}

func (s *Server) handleFleetSleepAll(w http.ResponseWriter, r *http.Request) {
	stopped := s.runtime.SleepAll()
	s.audit(r, nil, "owner", "fleet.sleep_all", "runtime", fmt.Sprintf("slept %d running apps", stopped))
	writeJSON(w, http.StatusOK, map[string]any{"slept": stopped})
}

// --- 2. Per-Topic Object / Blob Storage ---

func (s *Server) handleListTopicBlobs(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	blobs, err := appkit.ListBlobsInDir(s.runtime.BlobDir(t.Slug), "/apps/"+t.Slug)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"blobs": blobs})
}

func (s *Server) handleDeleteTopicBlob(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	blobID := r.PathValue("blobId")
	if err := appkit.DeleteBlobInDir(s.runtime.BlobDir(t.Slug), blobID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// --- 3. Inline Go Code IDE & Staging Preview Deployments ---

func (s *Server) handleSaveAndBuildSource(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Source    string `json:"source"`
		Changelog string `json:"changelog"`
		Preview   bool   `json:"preview"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&body); err != nil || strings.TrimSpace(body.Source) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "source code required"})
		return
	}
	res, err := s.builder.BuildFromSource(r.Context(), t, body.Source, body.Changelog, body.Preview)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	act := "app.ide_deploy"
	if body.Preview {
		act = "app.preview_deploy"
	}
	s.audit(r, &t.ID, "owner", act, t.Slug, res.Changelog)
	fresh, _ := s.store.GetTopicByID(r.Context(), t.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"result":      res,
		"topic":       fresh,
		"has_preview": s.runtime.HasPreview(t.Slug),
	})
}

func (s *Server) handlePromotePreview(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Changelog string `json:"changelog"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	res, err := s.builder.PromotePreview(r.Context(), t, body.Changelog)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	s.audit(r, &t.ID, "owner", "app.preview_promoted", t.Slug, fmt.Sprintf("v%d", res.Version))
	fresh, _ := s.store.GetTopicByID(r.Context(), t.ID)
	writeJSON(w, http.StatusOK, map[string]any{"result": res, "topic": fresh, "has_preview": false})
}

func (s *Server) handleDiscardPreview(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	s.builder.DiscardPreview(t.Slug)
	writeJSON(w, http.StatusOK, map[string]any{"discarded": true, "has_preview": false})
}

// --- 4. Cross-Topic Event Bus ---

func (s *Server) handleInternalEvent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Slug      string          `json:"slug"`
		EventType string          `json:"event_type"`
		Payload   json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if !s.runtime.ValidateAppToken(body.Slug, r.Header.Get("X-App-Token")) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized app token"})
		return
	}
	if !s.notifyLimiter.Allow("ev:" + body.Slug) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "event bus rate limit exceeded"})
		return
	}
	t, err := s.store.GetTopicBySlug(r.Context(), body.Slug)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "topic not found"})
		return
	}
	delivered := s.dispatchTopicEvent(r.Context(), t, body.EventType, body.Payload)
	writeJSON(w, http.StatusOK, map[string]any{"delivered": delivered})
}

func (s *Server) handleManualPublishEvent(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	var body struct {
		EventType string          `json:"event_type"`
		Payload   json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.EventType) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "event_type required"})
		return
	}
	delivered := s.dispatchTopicEvent(r.Context(), t, body.EventType, body.Payload)
	writeJSON(w, http.StatusOK, map[string]any{"delivered": delivered})
}

func (s *Server) dispatchTopicEvent(ctx context.Context, source *db.Topic, eventType string, payload json.RawMessage) int {
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	subs, err := s.store.MatchingSubscriptions(ctx, source.ID, eventType)
	if err != nil {
		slog.Warn("event bus lookup failed", "err", err)
		return 0
	}

	envelope, _ := json.Marshal(map[string]any{
		"source_slug": source.Slug,
		"event_type":  eventType,
		"payload":     json.RawMessage(payload),
		"timestamp":   time.Now().UTC().Format(time.RFC3339),
	})

	delivered := 0
	for _, sub := range subs {
		target, err := s.store.GetTopicByID(ctx, sub.TargetTopicID)
		if err != nil {
			continue
		}
		delivered++
		s.store.IncrementSubscriptionDelivery(ctx, sub.ID)

		subCopy := sub
		targetCopy := *target
		s.runBG(func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if subCopy.TargetAction == "app_webhook" && targetCopy.AppStatus == "ready" {
				_, _, callErr := s.runtime.CallEndpoint(bgCtx, &targetCopy, http.MethodPost, subCopy.TargetPayload, string(envelope))
				if callErr != nil {
					slog.Warn("event bus app delivery failed", "target", targetCopy.Slug, "err", callErr)
					return
				}
				_ = s.store.NotifyTopicDB(bgCtx, targetCopy.AppDBName, "app_updated", "event_bus:"+eventType)
				return
			}
			// agent_prompt delivery
			tid := targetCopy.ID
			msg := fmt.Sprintf("[Cross-Topic Event `%s` from @%s]\nInstruction: %s\nPayload:\n%s",
				eventType, source.Slug, subCopy.TargetPayload, string(payload))
			_ = s.harness.RunTurn(bgCtx, harness.ChatRequest{TopicID: &tid, Message: msg}, func(harness.AGUIEvent) {})
		})
	}

	_, _ = s.store.RecordTopicEvent(ctx, source.ID, eventType, payload, delivered)
	return delivered
}

func (s *Server) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	subs, err := s.store.ListSubscriptionsForTopic(r.Context(), t.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subs})
}

func (s *Server) handleCreateSubscription(w http.ResponseWriter, r *http.Request) {
	source, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	var body struct {
		EventType     string `json:"event_type"`
		TargetTopicID string `json:"target_topic_id"`
		TargetAction  string `json:"target_action"`
		TargetPayload string `json:"target_payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	targetID, err := uuid.Parse(body.TargetTopicID)
	if err != nil || targetID == source.ID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "valid target_topic_id (different from source) required"})
		return
	}
	sub := &db.TopicSubscription{
		SourceTopicID: source.ID,
		EventType:     strings.TrimSpace(body.EventType),
		TargetTopicID: targetID,
		TargetAction:  body.TargetAction,
		TargetPayload: body.TargetPayload,
		Enabled:       true,
	}
	if err := s.store.CreateSubscription(r.Context(), sub); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.audit(r, &source.ID, "owner", "eventbus.subscription_created", source.Slug, "event="+sub.EventType)
	subs, _ := s.store.ListSubscriptionsForTopic(r.Context(), source.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"subscriptions": subs})
}

func (s *Server) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	subID, err := uuid.Parse(r.PathValue("subId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid subscription id"})
		return
	}
	if err := s.store.DeleteSubscription(r.Context(), subID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListTopicEvents(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	events, err := s.store.ListTopicEvents(r.Context(), t.ID, 30)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}
