package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/builder"
	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/llm"
	mcpclient "github.com/kevindiu/kurokoAI/internal/mcp"
	"github.com/kevindiu/kurokoAI/internal/notify"
	appruntime "github.com/kevindiu/kurokoAI/internal/runtime"
	"github.com/kevindiu/kurokoAI/internal/topic"
)

// AGUIEvent represents a real-time Agent-User Interaction event streamed over SSE to the Main Shell.
type AGUIEvent struct {
	Type    string `json:"type"` // topic_routed, topic_drift, status, reasoning_delta, text_delta, tool_start, tool_end, subagent_start, subagent_end, approval_required, app_proposal, app_build_progress, app_ready, done, error
	Payload any    `json:"payload"`
}

// ChatRequest is sent by the Main Shell to initiate an Omni-Chat or Topic-scoped turn.
type ChatRequest struct {
	TopicID       *uuid.UUID  `json:"topic_id,omitempty"`
	Message       string      `json:"message"`
	FileIDs       []uuid.UUID `json:"file_ids,omitempty"`
	SkillSlug     string      `json:"skill_slug,omitempty"`
	Regenerate    bool        `json:"regenerate,omitempty"`
	EditMessageID *uuid.UUID  `json:"edit_message_id,omitempty"`
}

// Harness orchestrates topic routing, context compaction, multi-step tool execution,
// MCP bridge calls, HITL approval gates, and on-demand Go Topic Web App creation/evolution.
type Harness struct {
	cfg           *config.Config
	store         *db.Store
	llmRouter     *llm.Router
	topicRouter   *topic.Router
	builder       *builder.Builder
	runtime       *appruntime.Manager
	mcp           *mcpclient.Manager
	notifier      *notify.Dispatcher
	approvals     *ApprovalBroker
	onJobsChanged func(ctx context.Context)
}

func New(
	cfg *config.Config,
	store *db.Store,
	llmRouter *llm.Router,
	topicRouter *topic.Router,
	appBuilder *builder.Builder,
	rt *appruntime.Manager,
	mcpMgr *mcpclient.Manager,
	notifier *notify.Dispatcher,
) *Harness {
	return &Harness{
		cfg:         cfg,
		store:       store,
		llmRouter:   llmRouter,
		topicRouter: topicRouter,
		builder:     appBuilder,
		runtime:     rt,
		mcp:         mcpMgr,
		notifier:    notifier,
		approvals:   NewApprovalBroker(),
	}
}

// SetJobsChangedHook registers a callback invoked when the AI creates/deletes a scheduled cron job.
func (h *Harness) SetJobsChangedHook(fn func(ctx context.Context)) {
	h.onJobsChanged = fn
}

// ResolveApproval delivers a Human-in-the-Loop approval decision from the UI.
func (h *Harness) ResolveApproval(approvalID string, approved bool) bool {
	return h.approvals.Resolve(approvalID, approved)
}

// RunTurn executes a full conversational agent turn, streaming AG-UI events via emit.
func (h *Harness) RunTurn(ctx context.Context, req ChatRequest, emit func(AGUIEvent)) error {
	if !req.Regenerate && strings.TrimSpace(req.Message) == "" {
		return fmt.Errorf("message cannot be empty")
	}
	if (req.Regenerate || req.EditMessageID != nil) && (req.TopicID == nil || *req.TopicID == uuid.Nil) {
		return fmt.Errorf("topic_id is required for regenerate or edit")
	}

	// 0. Handle Regenerate / Edit & Re-run before routing & persisting
	var reusedUserMsg *db.Message
	if req.Regenerate {
		prevUser, err := h.store.DeleteMessagesAfterLastUser(ctx, *req.TopicID)
		if err != nil {
			return err
		}
		reusedUserMsg = prevUser
		req.Message = prevUser.Content
	} else if req.EditMessageID != nil {
		if err := h.store.DeleteMessagesFrom(ctx, *req.TopicID, *req.EditMessageID); err != nil {
			return err
		}
	}

	// 0b. Resolve optional Slash Command / Skill (/slug ...)
	var activeSkill *db.Skill
	llmUserMessage := req.Message
	skillSlug := strings.TrimSpace(req.SkillSlug)
	skillInput := req.Message
	if skillSlug == "" {
		if parsedSlug, rest, ok := ParseSlashCommand(req.Message); ok {
			skillSlug = parsedSlug
			skillInput = rest
		}
	}
	if skillSlug != "" {
		if sk, err := h.store.GetSkillBySlug(ctx, skillSlug); err == nil && sk != nil {
			activeSkill = sk
			llmUserMessage = ExpandSkillPrompt(sk, skillInput)
			emit(AGUIEvent{Type: "status", Payload: map[string]string{"text": fmt.Sprintf("Running skill %s /%s...", sk.Icon, sk.Slug)}})
		}
	}

	// 1. Route to existing or newly created Topic Space
	emit(AGUIEvent{Type: "status", Payload: map[string]string{"text": "Organizing topic..."}})
	routed, err := h.topicRouter.Route(ctx, req.Message, req.TopicID)
	if err != nil {
		return fmt.Errorf("topic routing failed: %w", err)
	}
	t := routed.Topic
	ctx = llm.WithTopicID(ctx, t.ID)
	emit(AGUIEvent{
		Type: "topic_routed",
		Payload: map[string]any{
			"topic":      t,
			"created":    routed.Created,
			"confidence": routed.Confidence,
			"reason":     routed.Reason,
		},
	})

	// 2. Persist user message (unless regenerating the existing last user message)
	var userMsg *db.Message
	if reusedUserMsg != nil {
		userMsg = reusedUserMsg
	} else {
		userMsg = &db.Message{
			TopicID: t.ID,
			Role:    "user",
			Content: req.Message,
		}
		if err := h.store.AddMessage(ctx, userMsg); err != nil {
			return err
		}
	}

	settings := h.llmRouter.Settings()
	hp := settings.Harness
	tp := settings.Topic

	// 2b. Optional Topic Drift Detection when chatting inside an existing established topic
	if tp.DriftDetectionEnabled && req.TopicID != nil && !routed.Created && t.MessageCount >= tp.DriftMinMessages {
		go func(topicCopy db.Topic, msgID uuid.UUID, msgText string) {
			driftCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if sug, err := h.topicRouter.DetectDrift(driftCtx, &topicCopy, msgText); err == nil && sug != nil {
				emit(AGUIEvent{
					Type: "topic_drift",
					Payload: map[string]any{
						"message_id":      msgID,
						"suggested_title": sug.SuggestedTitle,
						"suggested_slug":  sug.SuggestedSlug,
						"suggested_icon":  sug.SuggestedIcon,
						"summary":         sug.Summary,
						"reason":          sug.Reason,
					},
				})
			}
		}(*t, userMsg.ID, req.Message)
	}

	// 3. Load history & perform active context compaction if approaching budget
	histLimit := hp.HistoryFetchLimit
	if histLimit <= 0 {
		histLimit = 80
	}
	history, err := h.store.ListMessages(ctx, t.ID, histLimit)
	if err != nil {
		return err
	}
	history = h.maybeCompactHistory(ctx, t, history, emit)

	// 3b. Load multimodal attachments (images/PDFs) referenced in this turn
	attachments := h.loadMultimodalAttachments(ctx, t.ID, req.FileIDs)

	// 4. Assemble dynamic system prompt (global profile + topic memory + uploaded files + live App _meta/state + @topic cross-references + active skill)
	systemPrompt := h.buildSystemPrompt(ctx, t, req.Message, activeSkill)
	loadedMCPTools := map[string]llm.ToolDef{}
	tools := h.buildToolDefs(t, loadedMCPTools)

	// Convert persisted history to llm.Messages
	llmMsgs := make([]llm.Message, 0, len(history))
	for _, m := range history {
		content := m.Content
		if m.ID == userMsg.ID && activeSkill != nil {
			content = llmUserMessage
		}
		lm := llm.Message{
			Role:       m.Role,
			Content:    content,
			ToolCallID: m.ToolCallID,
		}
		if m.ID == userMsg.ID && len(attachments) > 0 {
			lm.Attachments = attachments
		}
		for _, tc := range m.ToolCalls {
			lm.ToolCalls = append(lm.ToolCalls, llm.ToolCall{
				ID:        tc.ID,
				Name:      tc.Name,
				Arguments: tc.Arguments,
			})
		}
		llmMsgs = append(llmMsgs, lm)
	}

	// 5. Agent ReAct Execution Loop (configurable max tool rounds per user turn)
	maxSteps := hp.MaxToolSteps
	if maxSteps <= 0 {
		maxSteps = 8
	}
	for step := range maxSteps {
		emit(AGUIEvent{Type: "status", Payload: map[string]string{"text": "Thinking..."}})

		resp, err := h.llmRouter.Generate(ctx, llm.RoleChat, llm.Request{
			System:      systemPrompt,
			Messages:    llmMsgs,
			Tools:       tools,
			MaxTokens:   hp.ChatMaxTokens,
			Temperature: hp.ChatTemperature,
		}, func(ev llm.StreamEvent) {
			if ev.ReasoningDelta != "" {
				emit(AGUIEvent{Type: "reasoning_delta", Payload: map[string]string{"delta": ev.ReasoningDelta}})
			}
			if ev.TextDelta != "" {
				emit(AGUIEvent{Type: "text_delta", Payload: map[string]string{"delta": ev.TextDelta}})
			}
		})
		if err != nil {
			return err
		}

		// Persist assistant message (text, reasoning metadata, and/or tool calls)
		var dbCalls []db.ToolCall
		for _, tc := range resp.ToolCalls {
			dbCalls = append(dbCalls, db.ToolCall{
				ID:        tc.ID,
				Name:      tc.Name,
				Arguments: tc.Arguments,
			})
		}
		var metaRaw json.RawMessage
		if strings.TrimSpace(resp.Reasoning) != "" {
			metaRaw, _ = json.Marshal(map[string]string{"reasoning": strings.TrimSpace(resp.Reasoning)})
		}
		asstMsg := &db.Message{
			TopicID:   t.ID,
			Role:      "assistant",
			Content:   resp.Text,
			ToolCalls: dbCalls,
			Meta:      metaRaw,
		}
		_ = h.store.AddMessage(ctx, asstMsg)

		llmMsgs = append(llmMsgs, llm.Message{
			Role:      "assistant",
			Content:   resp.Text,
			ToolCalls: resp.ToolCalls,
		})

		// If no tool calls, the turn is complete!
		if len(resp.ToolCalls) == 0 {
			break
		}

		// Execute requested tool calls
		for _, tc := range resp.ToolCalls {
			emit(AGUIEvent{
				Type: "tool_start",
				Payload: map[string]any{
					"id":        tc.ID,
					"name":      tc.Name,
					"arguments": string(tc.Arguments),
				},
			})

			resultStr, toolErr := h.executeTool(ctx, t, tc, loadedMCPTools, emit)
			if toolErr != nil {
				resultStr = fmt.Sprintf(`{"error": %q}`, toolErr.Error())
			}

			// Response Offloading: keep huge tool outputs out of the prompt context
			resultStr = h.offloadIfLarge(t.ID, tc.Name, resultStr)

			emit(AGUIEvent{
				Type: "tool_end",
				Payload: map[string]any{
					"id":     tc.ID,
					"name":   tc.Name,
					"ok":     toolErr == nil,
					"result": truncatePreview(resultStr, 800),
				},
			})

			toolMsg := &db.Message{
				TopicID:    t.ID,
				Role:       "tool",
				Content:    resultStr,
				ToolCallID: tc.ID,
			}
			_ = h.store.AddMessage(ctx, toolMsg)

			llmMsgs = append(llmMsgs, llm.Message{
				Role:       "tool",
				Content:    resultStr,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
			})
		}

		// Refresh topic metadata & tools in case build_topic_app or search_mcp_tools unlocked new tools
		if refreshed, err := h.store.GetTopicByID(ctx, t.ID); err == nil {
			t = refreshed
		}
		tools = h.buildToolDefs(t, loadedMCPTools)

		if step == maxSteps-1 {
			emit(AGUIEvent{Type: "text_delta", Payload: map[string]string{"delta": "\n\n(Reached maximum tool steps for this turn.)"}})
		}
	}

	// Reload fresh topic for final done payload
	if fresh, err := h.store.GetTopicByID(ctx, t.ID); err == nil {
		t = fresh
	}
	emit(AGUIEvent{Type: "done", Payload: map[string]any{"topic": t}})
	return nil
}

var topicMentionRe = regexp.MustCompile(`@([a-z0-9][a-z0-9-]{1,39})`)

func (h *Harness) buildSystemPrompt(ctx context.Context, t *db.Topic, userMessage string, activeSkill *db.Skill) string {
	var sb strings.Builder
	sb.WriteString("You are kurokoAI — a warm, ultra-capable personal AI assistant designed so ANYONE (including non-technical people) can accomplish tasks effortlessly.\n")
	sb.WriteString("Always respond in the same language the user uses (e.g., Cantonese / Traditional Chinese, English, Japanese, etc.).\n")
	sb.WriteString("Keep explanations clear, friendly, and free of scary technical jargon unless the user asks for technical details.\n\n")

	// Inject Global Profile Memory (cross-topic standing preferences & facts)
	if gmems, err := h.store.ListGlobalMemories(ctx, 25); err == nil && len(gmems) > 0 {
		sb.WriteString("## Global User Profile & Standing Preferences\n")
		for _, m := range gmems {
			pin := ""
			if m.Pinned {
				pin = " [PINNED]"
			}
			sb.WriteString(fmt.Sprintf("- [%s]%s %s\n", m.Category, pin, m.Content))
		}
		sb.WriteString("\n")
	}

	sb.WriteString(fmt.Sprintf("## Current Topic Space\n- Title: %s %s\n- Slug: %s\n- Summary: %s\n", t.Icon, t.Title, t.Slug, t.Summary))
	if t.AppStatus == "ready" {
		sb.WriteString(fmt.Sprintf("- Live Web App: /apps/%s/ (version v%d, isolated PostgreSQL DB: %s)\n", t.Slug, t.AppVersion, t.AppDBName))
	} else {
		sb.WriteString("- Live Web App: None yet\n")
	}

	// Inject live App _meta/state for seamless App -> Chat awareness
	if t.AppStatus == "ready" {
		if metaState, err := h.runtime.FetchMetaState(ctx, t); err == nil && metaState != "" {
			sb.WriteString("\n## Live Web App State (`/_meta/state`)\n")
			sb.WriteString(truncatePreview(metaState, 2500))
			sb.WriteString("\n")
		}
	}

	// Inject recent Topic Memories (summaries, facts, user UI events)
	settings := h.llmRouter.Settings()
	memLimit := settings.Harness.MemoryInjectLimit
	if memLimit <= 0 {
		memLimit = 12
	}
	if mems, err := h.store.ListMemories(ctx, t.ID, memLimit); err == nil && len(mems) > 0 {
		sb.WriteString("\n## Topic Memory\n")
		for _, m := range mems {
			pin := ""
			if m.Pinned {
				pin = " [PINNED]"
			}
			sb.WriteString(fmt.Sprintf("- [%s]%s %s\n", m.Kind, pin, m.Content))
		}
	}

	// Inject uploaded Topic Files
	if files, err := h.store.ListTopicFiles(ctx, t.ID); err == nil && len(files) > 0 {
		sb.WriteString("\n## Uploaded Files in This Topic\n")
		for _, f := range files {
			sb.WriteString(fmt.Sprintf("- %s (%s, %d bytes): %s\n", f.Filename, f.MimeType, f.SizeBytes, f.Summary))
		}
	}

	// Inject read-only context from any other Topic Spaces referenced via @<slug> in the user's message
	if mentions := topicMentionRe.FindAllStringSubmatch(userMessage, 5); len(mentions) > 0 {
		seen := map[string]bool{t.Slug: true}
		var crossBuf strings.Builder
		for _, m := range mentions {
			slug := m[1]
			if seen[slug] {
				continue
			}
			seen[slug] = true
			other, err := h.store.GetTopicBySlug(ctx, slug)
			if err != nil {
				continue
			}
			crossBuf.WriteString(fmt.Sprintf("### @%s (%s %s)\n- Summary: %s\n", other.Slug, other.Icon, other.Title, other.Summary))
			if other.AppStatus == "ready" {
				if meta, err := h.runtime.FetchMetaState(ctx, other); err == nil && meta != "" {
					crossBuf.WriteString("- Live App State: " + truncatePreview(meta, 1200) + "\n")
				}
			}
			if mems, err := h.store.ListMemories(ctx, other.ID, 5); err == nil && len(mems) > 0 {
				for _, mem := range mems {
					crossBuf.WriteString(fmt.Sprintf("- Memory [%s]: %s\n", mem.Kind, truncatePreview(mem.Content, 300)))
				}
			}
		}
		if crossBuf.Len() > 0 {
			sb.WriteString("\n## Referenced Other Topic Spaces (@mentions, read-only)\n")
			sb.WriteString(crossBuf.String())
		}
	}

	sb.WriteString("\n## How to Use Topic Web Apps\n")
	sb.WriteString("- For simple Q&A, just answer directly in chat.\n")
	sb.WriteString("- When the user is tracking, planning, calculating, comparing, collecting entries, or solving a recurring workflow where an interactive UI would genuinely help:\n")
	sb.WriteString("  - If the user EXPLICITLY asks to build/create/update a web app, tool, tracker, dashboard, or form -> call `build_topic_app` immediately!\n")
	sb.WriteString("  - If the user didn't explicitly ask yet, answer helpfully AND call `propose_web_app` so the UI shows a friendly 1-click button to generate the interactive web app.\n")
	sb.WriteString("- When a Web App already exists for this topic:\n")
	sb.WriteString("  - To inspect or summarize its data -> use `query_topic_db` or `inspect_topic_app`.\n")
	sb.WriteString("  - To add/modify features or fix a UI bug -> call `build_topic_app` with clear change instructions (existing PostgreSQL data is preserved!).\n")
	if custom := strings.TrimSpace(settings.Harness.CustomSystemPrompt); custom != "" {
		sb.WriteString("\n## Custom User Harness Instructions\n")
		sb.WriteString(custom)
		sb.WriteString("\n")
	}
	if activeSkill != nil && strings.TrimSpace(activeSkill.SystemPrompt) != "" {
		sb.WriteString(fmt.Sprintf("\n## Active Slash Skill (/%s — %s)\n", activeSkill.Slug, activeSkill.Name))
		sb.WriteString(strings.TrimSpace(activeSkill.SystemPrompt))
		sb.WriteString("\n")
	}
	return sb.String()
}

func (h *Harness) buildToolDefs(t *db.Topic, loadedMCPTools map[string]llm.ToolDef) []llm.ToolDef {
	tools := []llm.ToolDef{
		{
			Name:        "propose_web_app",
			Description: "Suggest building an interactive Topic Web App to the user via a friendly 1-click card when a UI would help solve their problem (use when the user did NOT explicitly ask to build it yet).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":    map[string]any{"type": "string", "description": "Short friendly name of the proposed app"},
					"reason":   map[string]any{"type": "string", "description": "1-sentence explanation of how this interactive app helps the user"},
					"features": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "2-4 concise feature bullet points"},
					"spec":     map[string]any{"type": "string", "description": "Detailed build prompt to run if the user clicks Create"},
				},
				"required": []string{"title", "reason", "spec"},
			},
		},
		{
			Name:        "build_topic_app",
			Description: "Create or evolve this topic's dedicated Go + PostgreSQL + Datastar Web App and automatically expose it at /apps/{slug}/. Runs static checks, compiles, smoke-tests, and launches it.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"spec":      map[string]any{"type": "string", "description": "Clear, complete specification of what the web app should do, its data fields/schemas, interactive controls, and user language"},
					"changelog": map[string]any{"type": "string", "description": "Short 1-line summary of this release"},
				},
				"required": []string{"spec"},
			},
		},
		{
			Name:        "save_memory",
			Description: "Save an important user preference, goal, or fact into this topic's durable memory.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"content": map[string]any{"type": "string", "description": "Concise fact or preference to remember"},
				},
				"required": []string{"content"},
			},
		},
		{
			Name:        "remember_global_fact",
			Description: "Save a cross-topic personal preference, profile detail, or standing rule (e.g. location, preferred currency/language, dietary needs, coding style) that applies across ALL future Topic Spaces.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"category": map[string]any{"type": "string", "description": "One of: preference, profile, workflow, constraint"},
					"content":  map[string]any{"type": "string", "description": "Concise cross-topic user fact or preference"},
					"pinned":   map[string]any{"type": "boolean", "description": "Pin high-priority standing rules so they are always injected first"},
				},
				"required": []string{"content"},
			},
		},
		{
			Name:        "spawn_subagents",
			Description: "Launch 1-4 isolated read-only sub-agents IN PARALLEL to research multiple angles, fetch/compare sources, or analyze topic DB subsets simultaneously without bloating this chat's context window.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tasks": map[string]any{
						"type":        "array",
						"description": "Independent parallel tasks to delegate",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"role":   map[string]any{"type": "string", "description": "Short 2-4 word role title (e.g. 'Price Researcher', 'DB Analyst')"},
								"prompt": map[string]any{"type": "string", "description": "Self-contained instructions and what to report back"},
							},
							"required": []string{"role", "prompt"},
						},
					},
				},
				"required": []string{"tasks"},
			},
		},
		{
			Name:        "manage_topic_cron",
			Description: "Create, list, or delete scheduled Cron Jobs for this Topic Space (e.g. daily summaries, periodic checks, or calling a topic app's /_cron endpoint).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":      map[string]any{"type": "string", "description": "One of: list, create, delete"},
					"name":        map[string]any{"type": "string", "description": "Short human-friendly job name (for create)"},
					"cron_expr":   map[string]any{"type": "string", "description": "Standard 5-field cron expression or descriptor like '0 9 * * *', '0 9 * * 1', '@daily', '@every 1h' (for create)"},
					"action_type": map[string]any{"type": "string", "description": "agent_prompt (runs AI prompt) or app_webhook (POSTs to topic app route)"},
					"payload":     map[string]any{"type": "string", "description": "Prompt text (for agent_prompt) or relative app path like /_cron/sync (for app_webhook)"},
					"notify_on":   map[string]any{"type": "string", "description": "Notification policy: none, error, or always"},
					"job_id":      map[string]any{"type": "string", "description": "Job UUID (for delete)"},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "send_notification",
			Description: "Proactively send a push notification to the user's configured Telegram / Discord / Slack / ntfy channels (useful for alerts, reminders, or scheduled digests).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":   map[string]any{"type": "string", "description": "Short notification title"},
					"message": map[string]any{"type": "string", "description": "Notification body text"},
				},
				"required": []string{"title", "message"},
			},
		},
		{
			Name:        "web_fetch",
			Description: "Fetch the text content of a public HTTP/HTTPS webpage URL.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{"type": "string", "description": "URL to fetch"},
				},
				"required": []string{"url"},
			},
		},
	}

	if t.AppStatus == "ready" {
		tools = append(tools,
			llm.ToolDef{
				Name:        "inspect_topic_app",
				Description: "Inspect this topic's running Web App live state (/_meta/state) and PostgreSQL database tables/schemas.",
				Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
			},
			llm.ToolDef{
				Name:        "query_topic_db",
				Description: "Run a safe READ ONLY PostgreSQL SELECT query against this topic's isolated database to answer questions about the user's app data.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"sql": map[string]any{"type": "string", "description": "SELECT query to execute"},
					},
					"required": []string{"sql"},
				},
			},
			llm.ToolDef{
				Name:        "call_topic_app",
				Description: "Send an HTTP request directly to this topic's running Go Web App (e.g., POST /items) to update data from chat.",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"method": map[string]any{"type": "string", "description": "HTTP method (GET, POST, PUT, DELETE)"},
						"path":   map[string]any{"type": "string", "description": "Relative route inside the app (e.g. /items)"},
						"body":   map[string]any{"type": "string", "description": "Optional JSON request body"},
					},
					"required": []string{"method", "path"},
				},
			},
		)
	}

	// Deferred MCP Tool Loading: expose directly when <= threshold; otherwise expose search_mcp_tools + dynamically activated tools
	mcpThresh := h.llmRouter.Settings().Harness.MCPDeferredThreshold
	if mcpThresh <= 0 {
		mcpThresh = 8
	}
	if h.mcp != nil && h.mcp.ToolCount() > 0 {
		if h.mcp.ToolCount() <= mcpThresh {
			tools = append(tools, h.mcp.ToolDefs()...)
		} else {
			tools = append(tools, llm.ToolDef{
				Name:        "search_mcp_tools",
				Description: fmt.Sprintf("Search and activate external MCP tools on demand (%s). Call this with a keyword before using an external MCP tool.", strings.Join(h.mcp.ServerSummaries(), ", ")),
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{"type": "string", "description": "Keyword to match MCP server or tool name"},
					},
					"required": []string{"query"},
				},
			})
			for _, def := range loadedMCPTools {
				tools = append(tools, def)
			}
		}
	}
	return tools
}

func (h *Harness) executeTool(ctx context.Context, t *db.Topic, tc llm.ToolCall, loadedMCPTools map[string]llm.ToolDef, emit func(AGUIEvent)) (string, error) {
	switch tc.Name {
	case "search_mcp_tools":
		var args struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(tc.Arguments, &args)
		matched := h.mcp.SearchTools(args.Query, 8)
		var names []string
		for _, def := range matched {
			loadedMCPTools[def.Name] = def
			names = append(names, def.Name+": "+def.Description)
		}
		out, _ := json.Marshal(map[string]any{
			"activated_tools": names,
			"note":            "These tools are now active and callable on your next step.",
		})
		return string(out), nil
	case "propose_web_app":
		var args struct {
			Title    string   `json:"title"`
			Reason   string   `json:"reason"`
			Features []string `json:"features"`
			Spec     string   `json:"spec"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		emit(AGUIEvent{Type: "app_proposal", Payload: args})
		return `{"proposed": true, "note": "App proposal card displayed to user"}`, nil

	case "build_topic_app":
		var args struct {
			Spec      string `json:"spec"`
			Changelog string `json:"changelog"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		res, err := h.builder.BuildApp(ctx, t, args.Spec, args.Changelog, func(stage, detail string) {
			emit(AGUIEvent{
				Type: "app_build_progress",
				Payload: map[string]string{
					"stage":  stage,
					"detail": detail,
					"slug":   t.Slug,
				},
			})
		})
		if err != nil {
			return "", err
		}
		emit(AGUIEvent{
			Type: "app_ready",
			Payload: map[string]any{
				"slug":      t.Slug,
				"url":       res.URL,
				"version":   res.Version,
				"changelog": res.Changelog,
			},
		})
		out, _ := json.Marshal(res)
		return string(out), nil

	case "inspect_topic_app":
		meta, _ := h.runtime.FetchMetaState(ctx, t)
		tables, err := h.store.InspectTopicDB(ctx, t.AppDBName)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{
			"url":        "/apps/" + t.Slug + "/",
			"version":    t.AppVersion,
			"db_name":    t.AppDBName,
			"meta_state": meta,
			"tables":     tables,
		})
		return string(out), nil

	case "query_topic_db":
		var args struct {
			SQL string `json:"sql"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		rows, err := h.store.QueryTopicDBReadOnly(ctx, t.AppDBName, args.SQL)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{"rows": rows, "count": len(rows)})
		return string(out), nil

	case "call_topic_app":
		var args struct {
			Method string `json:"method"`
			Path   string `json:"path"`
			Body   string `json:"body"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		status, body, err := h.runtime.CallEndpoint(ctx, t, args.Method, args.Path, args.Body)
		if err != nil {
			return "", err
		}
		// Trigger PostgreSQL NOTIFY so open tabs listening on app_updated refresh live
		_ = h.store.NotifyTopicDB(ctx, t.AppDBName, "app_updated", "chat_tool_update")
		out, _ := json.Marshal(map[string]any{"status": status, "body": body})
		return string(out), nil

	case "remember_global_fact":
		var args struct {
			Category string `json:"category"`
			Content  string `json:"content"`
			Pinned   bool   `json:"pinned"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		mem := &db.GlobalMemory{
			Category: args.Category,
			Content:  args.Content,
			Pinned:   args.Pinned,
		}
		if err := h.store.UpsertGlobalMemory(ctx, mem); err != nil {
			return "", err
		}
		return `{"saved": true, "scope": "global"}`, nil

	case "spawn_subagents":
		var args struct {
			Tasks []SubAgentTask `json:"tasks"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		if len(args.Tasks) == 0 {
			return "", fmt.Errorf("tasks array cannot be empty")
		}
		results := h.runParallelSubAgents(ctx, t, args.Tasks, emit)
		out, _ := json.Marshal(map[string]any{"results": results})
		return string(out), nil

	case "save_memory":
		var args struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		var vec []float32
		if vecs, err := h.llmRouter.Embed(ctx, []string{args.Content}); err == nil && len(vecs) > 0 {
			vec = vecs[0]
		}
		mem, err := h.store.AddMemory(ctx, t.ID, "fact", args.Content, vec)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(mem)
		return string(out), nil

	case "manage_topic_cron":
		var args struct {
			Action     string `json:"action"`
			Name       string `json:"name"`
			CronExpr   string `json:"cron_expr"`
			ActionType string `json:"action_type"`
			Payload    string `json:"payload"`
			NotifyOn   string `json:"notify_on"`
			JobID      string `json:"job_id"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		switch strings.ToLower(args.Action) {
		case "list":
			jobs, err := h.store.ListTopicJobs(ctx, t.ID)
			if err != nil {
				return "", err
			}
			out, _ := json.Marshal(map[string]any{"jobs": jobs})
			return string(out), nil
		case "create":
			if args.Name == "" || args.CronExpr == "" || args.Payload == "" {
				return "", fmt.Errorf("name, cron_expr, and payload are required to create a cron job")
			}
			j := &db.TopicJob{
				TopicID:    t.ID,
				Name:       args.Name,
				CronExpr:   args.CronExpr,
				ActionType: args.ActionType,
				Payload:    args.Payload,
				NotifyOn:   args.NotifyOn,
				Enabled:    true,
			}
			if err := h.store.CreateTopicJob(ctx, j); err != nil {
				return "", err
			}
			if h.onJobsChanged != nil {
				h.onJobsChanged(ctx)
			}
			out, _ := json.Marshal(map[string]any{"created": true, "job": j})
			return string(out), nil
		case "delete":
			jid, err := uuid.Parse(args.JobID)
			if err != nil {
				return "", fmt.Errorf("invalid job_id")
			}
			if err := h.store.DeleteTopicJob(ctx, jid); err != nil {
				return "", err
			}
			if h.onJobsChanged != nil {
				h.onJobsChanged(ctx)
			}
			return `{"deleted": true}`, nil
		default:
			return "", fmt.Errorf("unsupported action %q (use list, create, or delete)", args.Action)
		}

	case "send_notification":
		var args struct {
			Title   string `json:"title"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		if h.notifier == nil {
			return `{"delivered": 0, "note": "No notification channels configured"}`, nil
		}
		link := ""
		if t.AppStatus == "ready" {
			link = "/apps/" + t.Slug + "/"
		}
		n, err := h.notifier.SendAll(ctx, args.Title, args.Message, link)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{"delivered": n})
		return string(out), nil

	case "web_fetch":
		var args struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(tc.Arguments, &args); err != nil {
			return "", err
		}
		return fetchWebText(ctx, args.URL)

	default:
		if h.mcp != nil && h.mcp.IsMCPTool(tc.Name) {
			// Human-in-the-Loop (HITL) approval gate for external MCP tool invocations
			if h.llmRouter.Settings().RequireMCPApproval {
				approvalID := uuid.New().String()
				emit(AGUIEvent{
					Type: "approval_required",
					Payload: map[string]any{
						"approval_id": approvalID,
						"tool_name":   tc.Name,
						"arguments":   string(tc.Arguments),
						"reason":      "External MCP tool requires your approval before running.",
					},
				})
				timeoutSec := h.llmRouter.Settings().Harness.HITLApprovalTimeoutSec
				if timeoutSec <= 0 {
					timeoutSec = 120
				}
				approved, err := h.approvals.Wait(ctx, approvalID, time.Duration(timeoutSec)*time.Second)
				if err != nil {
					return "", fmt.Errorf("approval aborted: %w", err)
				}
				if !approved {
					return `{"denied": true, "message": "The user declined running this external tool."}`, nil
				}
			}
			return h.mcp.Call(ctx, tc.Name, tc.Arguments)
		}
		return "", fmt.Errorf("unknown tool %q", tc.Name)
	}
}

func (h *Harness) loadMultimodalAttachments(ctx context.Context, topicID uuid.UUID, fileIDs []uuid.UUID) []llm.Attachment {
	files, err := h.store.ListTopicFiles(ctx, topicID)
	if err != nil || len(files) == 0 {
		return nil
	}
	wantIDs := map[uuid.UUID]bool{}
	for _, id := range fileIDs {
		wantIDs[id] = true
	}
	cutoff := time.Now().Add(-5 * time.Minute)
	hp := h.llmRouter.Settings().Harness
	maxAtt := hp.MaxInlineAttachments
	if maxAtt <= 0 {
		maxAtt = 4
	}
	maxMB := int64(hp.MaxAttachmentMB)
	if maxMB <= 0 {
		maxMB = 10
	}
	var out []llm.Attachment
	for _, f := range files {
		if len(out) >= maxAtt {
			break
		}
		if !(strings.HasPrefix(f.MimeType, "image/") || f.MimeType == "application/pdf") {
			continue
		}
		// Attach if explicitly selected OR uploaded within the last 5 minutes
		if len(wantIDs) > 0 {
			if !wantIDs[f.ID] {
				continue
			}
		} else if f.CreatedAt.Before(cutoff) {
			continue
		}
		if f.SizeBytes > maxMB<<20 {
			continue
		}
		data, err := os.ReadFile(f.DiskPath)
		if err != nil {
			continue
		}
		out = append(out, llm.Attachment{
			Filename: f.Filename,
			MimeType: f.MimeType,
			Data:     data,
		})
	}
	return out
}

// maybeCompactHistory triggers Active Context Compaction when estimated tokens exceed the configured trigger ratio.
func (h *Harness) maybeCompactHistory(ctx context.Context, t *db.Topic, msgs []db.Message, emit func(AGUIEvent)) []db.Message {
	settings := h.llmRouter.Settings()
	budget := settings.ContextBudgetTokens
	if budget <= 0 {
		budget = 64000
	}
	ratio := settings.Harness.CompactionTriggerRatio
	if ratio <= 0 || ratio > 1 {
		ratio = 0.75
	}
	keepRecent := settings.Harness.CompactionKeepRecentMsgs
	if keepRecent <= 0 {
		keepRecent = 10
	}
	estTokens := 0
	for _, m := range msgs {
		estTokens += len(m.Content)/4 + 16
	}
	if estTokens < int(float64(budget)*ratio) || len(msgs) <= keepRecent+2 {
		return msgs
	}

	emit(AGUIEvent{Type: "status", Payload: map[string]string{"text": "Compacting long conversation memory..."}})
	split := len(msgs) - keepRecent
	older := msgs[:split]
	recent := msgs[split:]

	var transcript strings.Builder
	for _, m := range older {
		transcript.WriteString(fmt.Sprintf("%s: %s\n", m.Role, truncatePreview(m.Content, 500)))
	}
	resp, err := h.llmRouter.Generate(ctx, llm.RoleFast, llm.Request{
		System: "Distill the following earlier conversation into a concise, structured summary preserving key decisions, facts, numbers, and user preferences.",
		Messages: []llm.Message{
			{Role: "user", Content: transcript.String()},
		},
		MaxTokens: 600,
	}, nil)
	if err == nil && strings.TrimSpace(resp.Text) != "" {
		var vec []float32
		if vecs, eErr := h.llmRouter.Embed(ctx, []string{resp.Text}); eErr == nil && len(vecs) > 0 {
			vec = vecs[0]
		}
		_, _ = h.store.AddMemory(ctx, t.ID, "summary", resp.Text, vec)
		slog.Info("compacted topic context", "topic", t.Slug, "older_msgs", len(older))
	}
	return recent
}

func (h *Harness) offloadIfLarge(topicID uuid.UUID, toolName, content string) string {
	maxInline := h.llmRouter.Settings().Harness.ToolOutputOffloadBytes
	if maxInline <= 0 {
		maxInline = 16 * 1024
	}
	if len(content) <= maxInline {
		return content
	}
	scratchDir := filepath.Join(h.cfg.DataDir, "topics", topicID.String(), "scratch")
	_ = os.MkdirAll(scratchDir, 0o755)
	filename := fmt.Sprintf("%s-%d.txt", toolName, time.Now().UnixMilli())
	fullPath := filepath.Join(scratchDir, filename)
	_ = os.WriteFile(fullPath, []byte(content), 0o644)
	return content[:maxInline] + fmt.Sprintf("\n\n...[Output truncated (%d bytes total); full output saved at %s]", len(content), fullPath)
}

// validateExternalURL enforces SSRF protection by rejecting loopback, RFC1918 private,
// link-local/cloud-metadata (169.254.169.254), and non-HTTP(S) targets.
func validateExternalURL(ctx context.Context, rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("invalid URL scheme %q (only http/https allowed)", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("URL missing host")
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".local") || strings.HasSuffix(lowerHost, ".internal") {
		return fmt.Errorf("blocked internal host %q (SSRF protection)", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip) {
			return fmt.Errorf("blocked private/internal IP %s (SSRF protection)", ip.String())
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("resolve host %q: %w", host, err)
	}
	for _, ipAddr := range ips {
		if isBlockedIP(ipAddr.IP) {
			return fmt.Errorf("host %q resolved to blocked internal IP %s (SSRF protection)", host, ipAddr.IP.String())
		}
	}
	return nil
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	// Explicitly block CGNAT 100.64.0.0/10 (e.g. Tailscale / cloud internal)
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return true
	}
	return false
}

func fetchWebText(ctx context.Context, targetURL string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := validateExternalURL(reqCtx, targetURL); err != nil {
		return "", err
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			return validateExternalURL(req.Context(), req.URL.String())
		},
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "kurokoAI/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 48*1024))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func truncatePreview(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	return s[:maxChars] + "..."
}
