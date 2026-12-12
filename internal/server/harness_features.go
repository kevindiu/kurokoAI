package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/db"
)

func (s *Server) registerHarnessFeatureRoutes() {
	// Reusable Slash Commands & Skills
	s.mux.Handle("GET /api/skills", s.requireAuth(http.HandlerFunc(s.handleListSkills)))
	s.mux.Handle("POST /api/skills", s.requireAuth(http.HandlerFunc(s.handleUpsertSkill)))
	s.mux.Handle("DELETE /api/skills/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteSkill)))

	// Global Profile Memories (Cross-Topic Long-Term Memory)
	s.mux.Handle("GET /api/memories/global", s.requireAuth(http.HandlerFunc(s.handleListGlobalMemories)))
	s.mux.Handle("POST /api/memories/global", s.requireAuth(http.HandlerFunc(s.handleUpsertGlobalMemory)))
	s.mux.Handle("DELETE /api/memories/global/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteGlobalMemory)))

	// Per-Topic Memory Inspector (View / Add / Pin / Edit / Delete)
	s.mux.Handle("GET /api/topics/{id}/memories", s.requireAuth(http.HandlerFunc(s.handleListTopicMemories)))
	s.mux.Handle("POST /api/topics/{id}/memories", s.requireAuth(http.HandlerFunc(s.handleCreateTopicMemory)))
	s.mux.Handle("PATCH /api/topics/{id}/memories/{memId}", s.requireAuth(http.HandlerFunc(s.handleUpdateTopicMemory)))
	s.mux.Handle("DELETE /api/topics/{id}/memories/{memId}", s.requireAuth(http.HandlerFunc(s.handleDeleteTopicMemory)))
}

// --- Skills / Slash Commands ---

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	enabledOnly := r.URL.Query().Get("enabled") == "true"
	skills, err := s.store.ListSkills(r.Context(), enabledOnly)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": skills})
}

func (s *Server) handleUpsertSkill(w http.ResponseWriter, r *http.Request) {
	var sk db.Skill
	if err := json.NewDecoder(r.Body).Decode(&sk); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if strings.TrimSpace(sk.Name) == "" && strings.TrimSpace(sk.Slug) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name or slug is required"})
		return
	}
	if err := s.store.UpsertSkill(r.Context(), &sk); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.audit(r, nil, "owner", "skill.upserted", "/"+sk.Slug, sk.Name)
	skills, _ := s.store.ListSkills(r.Context(), false)
	writeJSON(w, http.StatusOK, map[string]any{"skill": sk, "skills": skills})
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid skill id"})
		return
	}
	if err := s.store.DeleteSkill(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.audit(r, nil, "owner", "skill.deleted", id.String(), "")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// --- Global Profile Memories ---

func (s *Server) handleListGlobalMemories(w http.ResponseWriter, r *http.Request) {
	mems, err := s.store.ListGlobalMemories(r.Context(), 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"memories": mems})
}

func (s *Server) handleUpsertGlobalMemory(w http.ResponseWriter, r *http.Request) {
	var mem db.GlobalMemory
	if err := json.NewDecoder(r.Body).Decode(&mem); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	if strings.TrimSpace(mem.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "content is required"})
		return
	}
	if err := s.store.UpsertGlobalMemory(r.Context(), &mem); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	mems, _ := s.store.ListGlobalMemories(r.Context(), 100)
	writeJSON(w, http.StatusOK, map[string]any{"memory": mem, "memories": mems})
}

func (s *Server) handleDeleteGlobalMemory(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid memory id"})
		return
	}
	if err := s.store.DeleteGlobalMemory(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// --- Per-Topic Memory Inspector ---

func (s *Server) handleListTopicMemories(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	mems, err := s.store.ListMemories(r.Context(), t.ID, 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"memories": mems})
}

func (s *Server) handleCreateTopicMemory(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Kind    string `json:"kind"`
		Content string `json:"content"`
		Pinned  bool   `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "content is required"})
		return
	}
	if strings.TrimSpace(body.Kind) == "" {
		body.Kind = "fact"
	}
	var vec []float32
	if vecs, err := s.llmRouter.Embed(r.Context(), []string{body.Content}); err == nil && len(vecs) > 0 {
		vec = vecs[0]
	}
	mem, err := s.store.AddMemory(r.Context(), t.ID, body.Kind, strings.TrimSpace(body.Content), vec)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if body.Pinned {
		p := true
		mem, _ = s.store.UpdateTopicMemory(r.Context(), t.ID, mem.ID, "", "", &p)
	}
	mems, _ := s.store.ListMemories(r.Context(), t.ID, 100)
	writeJSON(w, http.StatusCreated, map[string]any{"memory": mem, "memories": mems})
}

func (s *Server) handleUpdateTopicMemory(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	memID, err := uuid.Parse(r.PathValue("memId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid memory id"})
		return
	}
	var body struct {
		Kind    string `json:"kind"`
		Content string `json:"content"`
		Pinned  *bool  `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	mem, err := s.store.UpdateTopicMemory(r.Context(), t.ID, memID, body.Content, body.Kind, body.Pinned)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"memory": mem})
}

func (s *Server) handleDeleteTopicMemory(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTopicParam(w, r)
	if !ok {
		return
	}
	memID, err := uuid.Parse(r.PathValue("memId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid memory id"})
		return
	}
	if err := s.store.DeleteTopicMemory(r.Context(), t.ID, memID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}
