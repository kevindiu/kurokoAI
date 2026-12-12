package topic

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/llm"
)

// RouteResult describes how an incoming message was routed to a Topic Space.
type RouteResult struct {
	Topic      *db.Topic `json:"topic"`
	Created    bool      `json:"created"`
	Confidence float64   `json:"confidence"`
	Reason     string    `json:"reason,omitempty"`
}

// DriftSuggestion is returned when a user inside an existing topic clearly switches to an unrelated subject.
type DriftSuggestion struct {
	Drifted        bool    `json:"drifted"`
	Confidence     float64 `json:"confidence"`
	SuggestedTitle string  `json:"suggested_title"`
	SuggestedSlug  string  `json:"suggested_slug"`
	SuggestedIcon  string  `json:"suggested_icon"`
	Summary        string  `json:"summary"`
	Reason         string  `json:"reason"`
}

// Router automatically classifies incoming Omni-Inbox prompts into existing or newly created Topic Spaces.
type Router struct {
	store     *db.Store
	llmRouter *llm.Router
}

func NewRouter(store *db.Store, llmRouter *llm.Router) *Router {
	return &Router{
		store:     store,
		llmRouter: llmRouter,
	}
}

type classifierDecision struct {
	Action     string  `json:"action"`   // "attach" or "create"
	TopicID    string  `json:"topic_id"` // when action == "attach"
	Title      string  `json:"title"`    // when action == "create"
	Slug       string  `json:"slug"`     // URL-safe English slug
	Icon       string  `json:"icon"`     // single emoji
	Summary    string  `json:"summary"`  // concise 1-sentence summary
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
}

// Route resolves which Topic Space should handle a user message.
// If explicitTopicID is provided, it attaches directly to that topic.
// Otherwise, it uses pgvector candidate retrieval + Fast LLM classification.
func (r *Router) Route(ctx context.Context, userMessage string, explicitTopicID *uuid.UUID) (*RouteResult, error) {
	if explicitTopicID != nil && *explicitTopicID != uuid.Nil {
		t, err := r.store.GetTopicByID(ctx, *explicitTopicID)
		if err != nil {
			return nil, fmt.Errorf("load topic %s: %w", explicitTopicID, err)
		}
		return &RouteResult{Topic: t, Created: false, Confidence: 1.0}, nil
	}

	// 1. Optional embedding retrieval via pgvector
	var queryVec []float32
	if vecs, err := r.llmRouter.Embed(ctx, []string{userMessage}); err == nil && len(vecs) > 0 {
		queryVec = vecs[0]
	}

	tp := r.llmRouter.Settings().Topic
	candLimit := tp.CandidateTopicLimit
	if candLimit <= 0 {
		candLimit = 10
	}
	candidates, err := r.store.SearchSimilarTopics(ctx, queryVec, candLimit)
	if err != nil {
		return nil, fmt.Errorf("search candidate topics: %w", err)
	}

	// 2. Ask Fast LLM to classify (or create new topic metadata)
	decision, err := r.classifyWithLLM(ctx, userMessage, candidates)
	if err != nil {
		slog.Warn("fast LLM topic classification failed, using fallback", "err", err)
		title := fallbackTitle(userMessage)
		t, createErr := r.store.CreateTopic(ctx, title, db.SanitizeSlug(title), "💬", title)
		if createErr != nil {
			return nil, createErr
		}
		if len(queryVec) > 0 {
			_ = r.store.SaveTopicEmbedding(ctx, t.ID, queryVec)
		}
		return &RouteResult{Topic: t, Created: true, Confidence: 0.5, Reason: "fallback creation"}, nil
	}

	if strings.EqualFold(decision.Action, "attach") && decision.TopicID != "" {
		if tid, parseErr := uuid.Parse(decision.TopicID); parseErr == nil {
			if existing, getErr := r.store.GetTopicByID(ctx, tid); getErr == nil {
				return &RouteResult{
					Topic:      existing,
					Created:    false,
					Confidence: decision.Confidence,
					Reason:     decision.Reason,
				}, nil
			}
		}
	}

	// Create new Topic Space
	title := strings.TrimSpace(decision.Title)
	if title == "" {
		title = fallbackTitle(userMessage)
	}
	slug := db.SanitizeSlug(decision.Slug)
	if slug == "" {
		slug = db.SanitizeSlug(title)
	}
	icon := strings.TrimSpace(decision.Icon)
	if icon == "" {
		icon = "✨"
	}

	t, err := r.store.CreateTopic(ctx, title, slug, icon, strings.TrimSpace(decision.Summary))
	if err != nil {
		return nil, err
	}

	// Persist topic embedding asynchronously if embedding provider is configured
	if len(queryVec) > 0 {
		_ = r.store.SaveTopicEmbedding(ctx, t.ID, queryVec)
	} else {
		go func(topicID uuid.UUID, text string) {
			bgCtx := context.Background()
			if vecs, err := r.llmRouter.Embed(bgCtx, []string{text}); err == nil && len(vecs) > 0 {
				_ = r.store.SaveTopicEmbedding(bgCtx, topicID, vecs[0])
			}
		}(t.ID, title+" — "+decision.Summary)
	}

	return &RouteResult{
		Topic:      t,
		Created:    true,
		Confidence: decision.Confidence,
		Reason:     decision.Reason,
	}, nil
}

func (r *Router) classifyWithLLM(ctx context.Context, userMessage string, candidates []db.Topic) (*classifierDecision, error) {
	var sb strings.Builder
	sb.WriteString("You are the Topic Router for kurokoAI.\n")
	sb.WriteString("Your job: decide whether the user's message belongs to an existing Topic Space or should start a new Topic Space.\n")
	sb.WriteString("Return STRICT JSON only with fields:\n")
	sb.WriteString(`{"action":"attach"|"create","topic_id":"uuid-if-attach","title":"concise title in user's language (max 40 chars)","slug":"short-english-kebab-slug","icon":"single emoji","summary":"1-sentence topic description","confidence":0.0-1.0,"reason":"brief reason"}` + "\n")
	sb.WriteString("Rules:\n")
	sb.WriteString("- Attach ONLY if the message clearly continues the same ongoing project, problem, or life area.\n")
	sb.WriteString("- Otherwise create a new topic.\n")
	sb.WriteString("- slug MUST be lowercase ASCII kebab-case (e.g. 'tokyo-trip', 'monthly-budget', 'habit-tracker').\n")

	var prompt strings.Builder
	if len(candidates) > 0 {
		prompt.WriteString("Existing Topic Spaces:\n")
		for _, c := range candidates {
			prompt.WriteString(fmt.Sprintf("- id=%s | title=%q | slug=%q | summary=%q | has_app=%v\n",
				c.ID, c.Title, c.Slug, c.Summary, c.AppStatus == "ready"))
		}
		prompt.WriteString("\n")
	} else {
		prompt.WriteString("Existing Topic Spaces: (none yet — you MUST use action=\"create\")\n\n")
	}
	prompt.WriteString("New User Message:\n")
	prompt.WriteString(userMessage)

	temp := r.llmRouter.Settings().Topic.ClassifierTemperature
	resp, err := r.llmRouter.Generate(ctx, llm.RoleFast, llm.Request{
		System:      sb.String(),
		Messages:    []llm.Message{{Role: "user", Content: prompt.String()}},
		MaxTokens:   300,
		Temperature: &temp,
		JSONMode:    true,
	}, nil)
	if err != nil {
		return nil, err
	}

	raw := extractJSON(resp.Text)
	var dec classifierDecision
	if err := json.Unmarshal([]byte(raw), &dec); err != nil {
		return nil, fmt.Errorf("parse classifier JSON (%s): %w", raw, err)
	}
	return &dec, nil
}

func extractJSON(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func fallbackTitle(msg string) string {
	msg = strings.TrimSpace(strings.ReplaceAll(msg, "\n", " "))
	runes := []rune(msg)
	if len(runes) > 36 {
		return string(runes[:36]) + "..."
	}
	if len(runes) == 0 {
		return "New Topic"
	}
	return msg
}

// DetectDrift checks whether a new user message inside an existing Topic Space has drifted
// to a completely different subject and should offer a 1-click split into a new topic.
func (r *Router) DetectDrift(ctx context.Context, current *db.Topic, userMessage string) (*DriftSuggestion, error) {
	if current == nil || len(strings.TrimSpace(userMessage)) < 8 {
		return nil, nil
	}
	prompt := fmt.Sprintf(
		"Current Topic:\n- Title: %s\n- Summary: %s\n- Has App: %v\n\nNew User Message:\n%s\n\n"+
			"Return STRICT JSON: {\"drifted\":bool,\"confidence\":0.0-1.0,\"suggested_title\":\"...\",\"suggested_slug\":\"kebab-case\",\"suggested_icon\":\"emoji\",\"summary\":\"1 sentence\",\"reason\":\"brief reason\"}.\n"+
			"Set drifted=true ONLY if the user clearly switched to a completely unrelated life/work topic (NOT follow-up questions, tweaks, or app changes).",
		current.Title, current.Summary, current.AppStatus == "ready", userMessage,
	)
	temp := r.llmRouter.Settings().Topic.ClassifierTemperature
	resp, err := r.llmRouter.Generate(ctx, llm.RoleFast, llm.Request{
		System:      "You detect topic drift accurately and conservatively. Return strict JSON only.",
		Messages:    []llm.Message{{Role: "user", Content: prompt}},
		MaxTokens:   220,
		Temperature: &temp,
		JSONMode:    true,
	}, nil)
	if err != nil {
		return nil, err
	}
	var sug DriftSuggestion
	if err := json.Unmarshal([]byte(extractJSON(resp.Text)), &sug); err != nil {
		return nil, err
	}
	tp := r.llmRouter.Settings().Topic
	if !tp.DriftDetectionEnabled {
		return nil, nil
	}
	thresh := tp.DriftConfidenceThreshold
	if thresh <= 0 {
		thresh = 0.78
	}
	if !sug.Drifted || sug.Confidence < thresh {
		return nil, nil
	}
	sug.SuggestedSlug = db.SanitizeSlug(sug.SuggestedSlug)
	if sug.SuggestedIcon == "" {
		sug.SuggestedIcon = "✨"
	}
	return &sug, nil
}
