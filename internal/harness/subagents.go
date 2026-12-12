package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/llm"
)

// ParseSlashCommand detects a leading `/slug` command in a user message (e.g. "/research best Tokyo ramen").
func ParseSlashCommand(msg string) (slug, rest string, ok bool) {
	trimmed := strings.TrimSpace(msg)
	if !strings.HasPrefix(trimmed, "/") || len(trimmed) < 2 {
		return "", trimmed, false
	}
	// Ignore URLs or paths like "/apps/foo"
	if strings.HasPrefix(trimmed, "/apps/") || strings.HasPrefix(trimmed, "/api/") {
		return "", trimmed, false
	}
	parts := strings.SplitN(trimmed[1:], " ", 2)
	cand := db.SanitizeSlug(parts[0])
	if cand == "" {
		return "", trimmed, false
	}
	if len(parts) == 2 {
		return cand, strings.TrimSpace(parts[1]), true
	}
	return cand, "", true
}

// ExpandSkillPrompt expands a Skill's PromptTemplate with user input.
func ExpandSkillPrompt(sk *db.Skill, input string) string {
	if sk == nil {
		return input
	}
	tpl := strings.TrimSpace(sk.PromptTemplate)
	if tpl == "" {
		return input
	}
	if strings.Contains(tpl, "{{input}}") {
		return strings.TrimSpace(strings.ReplaceAll(tpl, "{{input}}", input))
	}
	if input == "" {
		return tpl
	}
	return tpl + "\n\n" + input
}

// SubAgentTask defines one isolated parallel sub-agent assignment.
type SubAgentTask struct {
	Role   string `json:"role"`
	Prompt string `json:"prompt"`
}

// SubAgentResult captures the output of one completed sub-agent task.
type SubAgentResult struct {
	ID         string `json:"id"`
	Role       string `json:"role"`
	Output     string `json:"output,omitempty"`
	Error      string `json:"error,omitempty"`
	Steps      int    `json:"steps"`
	DurationMs int64  `json:"duration_ms"`
}

// runParallelSubAgents executes multiple isolated read-only sub-agents concurrently,
// each with its own fresh context window and bounded tool step budget, streaming progress via emit.
func (h *Harness) runParallelSubAgents(ctx context.Context, t *db.Topic, tasks []SubAgentTask, emit func(AGUIEvent)) []SubAgentResult {
	hp := h.llmRouter.Settings().Harness
	maxAgents := hp.MaxSubAgents
	if maxAgents <= 0 {
		maxAgents = 4
	}
	if len(tasks) > maxAgents {
		tasks = tasks[:maxAgents]
	}
	maxSteps := hp.SubAgentMaxSteps
	if maxSteps <= 0 {
		maxSteps = 5
	}

	results := make([]SubAgentResult, len(tasks))
	var wg sync.WaitGroup

	for i, task := range tasks {
		wg.Add(1)
		go func(idx int, tk SubAgentTask) {
			defer wg.Done()
			start := time.Now()
			subID := uuid.NewString()[:8]
			role := strings.TrimSpace(tk.Role)
			if role == "" {
				role = fmt.Sprintf("Sub-Agent %d", idx+1)
			}
			emit(AGUIEvent{
				Type: "subagent_start",
				Payload: map[string]any{
					"id":     subID,
					"role":   role,
					"prompt": truncatePreview(tk.Prompt, 180),
				},
			})

			output, steps, err := h.runSingleSubAgent(ctx, t, role, tk.Prompt, maxSteps)
			res := SubAgentResult{
				ID:         subID,
				Role:       role,
				Output:     output,
				Steps:      steps,
				DurationMs: time.Since(start).Milliseconds(),
			}
			if err != nil {
				res.Error = err.Error()
			}
			results[idx] = res

			emit(AGUIEvent{
				Type: "subagent_end",
				Payload: map[string]any{
					"id":          subID,
					"role":        role,
					"status":      map[bool]string{true: "error", false: "done"}[err != nil],
					"preview":     truncatePreview(output, 220),
					"error":       res.Error,
					"steps":       steps,
					"duration_ms": res.DurationMs,
				},
			})
		}(i, task)
	}

	wg.Wait()
	return results
}

func (h *Harness) runSingleSubAgent(ctx context.Context, t *db.Topic, role, prompt string, maxSteps int) (string, int, error) {
	subCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	// Sub-agents get a safe read-only toolset so parallel execution never mutates state concurrently.
	subTools := []llm.ToolDef{
		{
			Name:        "web_fetch",
			Description: "Fetch public HTTP/HTTPS webpage text for research.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{"type": "string"},
				},
				"required": []string{"url"},
			},
		},
	}
	if t != nil && t.AppStatus == "ready" && h.store != nil {
		subTools = append(subTools, llm.ToolDef{
			Name:        "query_topic_db",
			Description: "Run a read-only PostgreSQL SELECT query against this topic's database.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"sql": map[string]any{"type": "string"},
				},
				"required": []string{"sql"},
			},
		})
	}

	sysPrompt := fmt.Sprintf(
		"You are an isolated kurokoAI Sub-Agent acting as %q.\n"+
			"Complete your focused assignment accurately and concisely using read-only tools when needed.\n"+
			"Return a clear, well-structured factual report for the coordinator agent.",
		role,
	)
	msgs := []llm.Message{{Role: "user", Content: prompt}}

	var finalText string
	steps := 0
	for step := 0; step < maxSteps; step++ {
		if subCtx.Err() != nil {
			return finalText, steps, subCtx.Err()
		}
		steps++
		resp, err := h.llmRouter.Generate(subCtx, llm.RoleFast, llm.Request{
			System:    sysPrompt,
			Messages:  msgs,
			Tools:     subTools,
			MaxTokens: 2048,
		}, nil)
		if err != nil {
			return finalText, steps, err
		}
		finalText = resp.Text
		msgs = append(msgs, llm.Message{
			Role:      "assistant",
			Content:   resp.Text,
			ToolCalls: resp.ToolCalls,
		})
		if len(resp.ToolCalls) == 0 {
			return finalText, steps, nil
		}

		for _, tc := range resp.ToolCalls {
			var out string
			var toolErr error
			switch tc.Name {
			case "web_fetch":
				var args struct {
					URL string `json:"url"`
				}
				_ = json.Unmarshal(tc.Arguments, &args)
				out, toolErr = fetchWebText(subCtx, args.URL)
			case "query_topic_db":
				var args struct {
					SQL string `json:"sql"`
				}
				_ = json.Unmarshal(tc.Arguments, &args)
				if h.store != nil && t != nil {
					rows, qErr := h.store.QueryTopicDBReadOnly(subCtx, t.AppDBName, args.SQL)
					if qErr != nil {
						toolErr = qErr
					} else {
						b, _ := json.Marshal(rows)
						out = string(b)
					}
				}
			default:
				toolErr = fmt.Errorf("tool %q not permitted in read-only sub-agent", tc.Name)
			}
			if toolErr != nil {
				out = fmt.Sprintf(`{"error": %q}`, toolErr.Error())
			}
			msgs = append(msgs, llm.Message{
				Role:       "tool",
				Content:    truncatePreview(out, 8000),
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
			})
		}
	}
	return finalText, steps, nil
}
