package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// --- Message Editing & Regeneration ---

// DeleteMessagesFrom removes fromMsgID and every subsequent message in the same topic (for Edit & Re-run).
func (s *Store) DeleteMessagesFrom(ctx context.Context, topicID, fromMsgID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		DELETE FROM messages
		WHERE topic_id = $1
		  AND created_at >= (SELECT created_at FROM messages WHERE id = $2 AND topic_id = $1)
	`, topicID, fromMsgID)
	return err
}

// DeleteMessagesAfterLastUser deletes assistant/tool replies following the latest user message
// and returns that latest user message so the harness can regenerate cleanly.
func (s *Store) DeleteMessagesAfterLastUser(ctx context.Context, topicID uuid.UUID) (*Message, error) {
	var msg Message
	var tcRaw, metaRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, topic_id, role, content, tool_calls, tool_call_id, meta, created_at
		FROM messages
		WHERE topic_id = $1 AND role = 'user'
		ORDER BY created_at DESC
		LIMIT 1
	`, topicID).Scan(&msg.ID, &msg.TopicID, &msg.Role, &msg.Content, &tcRaw, &msg.ToolCallID, &metaRaw, &msg.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("no user message found to regenerate: %w", err)
	}
	if len(metaRaw) > 0 {
		msg.Meta = metaRaw
	}
	_, err = s.pool.Exec(ctx, `
		DELETE FROM messages
		WHERE topic_id = $1 AND created_at > $2
	`, topicID, msg.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &msg, nil
}

// --- Topic Memory Management ---

func (s *Store) UpdateTopicMemory(ctx context.Context, topicID, memID uuid.UUID, content, kind string, pinned *bool) (*TopicMemory, error) {
	var cur TopicMemory
	err := s.pool.QueryRow(ctx, `
		SELECT id, topic_id, kind, content, pinned, created_at
		FROM topic_memories WHERE id = $1 AND topic_id = $2
	`, memID, topicID).Scan(&cur.ID, &cur.TopicID, &cur.Kind, &cur.Content, &cur.Pinned, &cur.CreatedAt)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(content) != "" {
		cur.Content = strings.TrimSpace(content)
	}
	if strings.TrimSpace(kind) != "" {
		cur.Kind = strings.TrimSpace(kind)
	}
	if pinned != nil {
		cur.Pinned = *pinned
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE topic_memories SET content = $3, kind = $4, pinned = $5 WHERE id = $1 AND topic_id = $2
	`, cur.ID, topicID, cur.Content, cur.Kind, cur.Pinned)
	if err != nil {
		return nil, err
	}
	return &cur, nil
}

func (s *Store) DeleteTopicMemory(ctx context.Context, topicID, memID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM topic_memories WHERE id = $1 AND topic_id = $2`, memID, topicID)
	return err
}

// --- Global Profile Memories (Cross-Topic Long-Term Memory) ---

func (s *Store) ListGlobalMemories(ctx context.Context, limit int) ([]GlobalMemory, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, category, content, pinned, created_at, updated_at
		FROM global_memories
		ORDER BY pinned DESC, updated_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []GlobalMemory{}
	for rows.Next() {
		var m GlobalMemory
		if err := rows.Scan(&m.ID, &m.Category, &m.Content, &m.Pinned, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) UpsertGlobalMemory(ctx context.Context, mem *GlobalMemory) error {
	if mem.ID == uuid.Nil {
		mem.ID = uuid.New()
	}
	if strings.TrimSpace(mem.Category) == "" {
		mem.Category = "preference"
	}
	mem.Content = strings.TrimSpace(mem.Content)
	if mem.Content == "" {
		return fmt.Errorf("memory content cannot be empty")
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO global_memories (id, category, content, pinned)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET
			category = EXCLUDED.category,
			content = EXCLUDED.content,
			pinned = EXCLUDED.pinned,
			updated_at = NOW()
		RETURNING created_at, updated_at
	`, mem.ID, mem.Category, mem.Content, mem.Pinned).Scan(&mem.CreatedAt, &mem.UpdatedAt)
}

func (s *Store) DeleteGlobalMemory(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM global_memories WHERE id = $1`, id)
	return err
}

// --- Reusable Skills / Slash Commands (/slug) ---

func (s *Store) seedDefaultSkills(ctx context.Context) {
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM skills`).Scan(&count); err != nil || count > 0 {
		return
	}
	defaults := []Skill{
		{
			Slug:           "research",
			Name:           "Parallel Deep Research",
			Description:    "Dispatch parallel sub-agents to compare options, prices, or technical tradeoffs and synthesize a clear verdict.",
			Icon:           "🔬",
			PromptTemplate: "Conduct thorough parallel research on: {{input}}\nUse spawn_subagents to investigate different angles simultaneously, then provide a structured comparison table and concrete recommendation.",
			SystemPrompt:   "Always decompose the research topic into 2-4 focused sub-agent tasks using spawn_subagents before synthesizing your final answer.",
			AllowedTools:   []string{"spawn_subagents", "web_fetch"},
			Enabled:        true,
		},
		{
			Slug:           "summarize",
			Name:           "Executive Summary",
			Description:    "Distill this topic's conversation, files, and app data into crisp bullet points and next actions.",
			Icon:           "📝",
			PromptTemplate: "Summarize our current progress, key decisions, and open action items in this topic. Extra focus: {{input}}",
			SystemPrompt:   "Produce a scannable summary with sections: Key Decisions, Current State, and Recommended Next Steps.",
			Enabled:        true,
		},
		{
			Slug:           "daily-brief",
			Name:           "Daily Action Brief",
			Description:    "Inspect this topic's live web app data and memories to produce a prioritized briefing for today.",
			Icon:           "☀️",
			PromptTemplate: "Check this topic's live database/app state and memories to generate today's prioritized brief. Focus: {{input}}",
			SystemPrompt:   "Query live topic database state first if an app exists, highlight urgent items or anomalies, and keep it concise.",
			Enabled:        true,
		},
		{
			Slug:           "audit-app",
			Name:           "Audit Topic Web App",
			Description:    "Review this topic's generated Go app for UX polish, edge cases, data validation, and performance.",
			Icon:           "🛡️",
			PromptTemplate: "Inspect the current topic web app's source code and schema, identify the top 3 concrete UX/reliability improvements, and ask if I'd like you to apply them. Focus: {{input}}",
			SystemPrompt:   "Focus on practical reliability, SQL query safety, responsive mobile layout, and intuitive UX for everyday users.",
			Enabled:        true,
		},
		{
			Slug:           "brainstorm",
			Name:           "Structured Brainstorm",
			Description:    "Explore 3 distinct approaches (quick win, balanced, ambitious) with pros/cons before committing.",
			Icon:           "💡",
			PromptTemplate: "Brainstorm 3 distinct approaches for: {{input}}\nCompare effort, tradeoffs, and recommend the best starting point.",
			SystemPrompt:   "Give concrete, non-generic ideas tailored to the user's global profile and topic context.",
			Enabled:        true,
		},
	}
	for i := range defaults {
		_ = s.UpsertSkill(ctx, &defaults[i])
	}
}

func (s *Store) ListSkills(ctx context.Context, enabledOnly bool) ([]Skill, error) {
	query := `SELECT id, slug, name, description, icon, prompt_template, system_prompt, allowed_tools, enabled, created_at, updated_at FROM skills`
	if enabledOnly {
		query += ` WHERE enabled = TRUE`
	}
	query += ` ORDER BY slug ASC`
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Skill{}
	for rows.Next() {
		var sk Skill
		var toolsRaw []byte
		if err := rows.Scan(&sk.ID, &sk.Slug, &sk.Name, &sk.Description, &sk.Icon, &sk.PromptTemplate, &sk.SystemPrompt, &toolsRaw, &sk.Enabled, &sk.CreatedAt, &sk.UpdatedAt); err != nil {
			return nil, err
		}
		if len(toolsRaw) > 0 {
			_ = json.Unmarshal(toolsRaw, &sk.AllowedTools)
		}
		if sk.AllowedTools == nil {
			sk.AllowedTools = []string{}
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}

func (s *Store) GetSkillBySlug(ctx context.Context, slug string) (*Skill, error) {
	clean := SanitizeSlug(strings.TrimPrefix(strings.TrimSpace(slug), "/"))
	if clean == "" {
		return nil, fmt.Errorf("empty skill slug")
	}
	var sk Skill
	var toolsRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, slug, name, description, icon, prompt_template, system_prompt, allowed_tools, enabled, created_at, updated_at
		FROM skills WHERE slug = $1 AND enabled = TRUE
	`, clean).Scan(&sk.ID, &sk.Slug, &sk.Name, &sk.Description, &sk.Icon, &sk.PromptTemplate, &sk.SystemPrompt, &toolsRaw, &sk.Enabled, &sk.CreatedAt, &sk.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if len(toolsRaw) > 0 {
		_ = json.Unmarshal(toolsRaw, &sk.AllowedTools)
	}
	if sk.AllowedTools == nil {
		sk.AllowedTools = []string{}
	}
	return &sk, nil
}

func (s *Store) UpsertSkill(ctx context.Context, sk *Skill) error {
	if sk.ID == uuid.Nil {
		sk.ID = uuid.New()
	}
	sk.Slug = SanitizeSlug(strings.TrimPrefix(strings.TrimSpace(sk.Slug), "/"))
	if sk.Slug == "" {
		sk.Slug = SanitizeSlug(sk.Name)
	}
	if sk.Slug == "" {
		return fmt.Errorf("skill slug is required")
	}
	if strings.TrimSpace(sk.Name) == "" {
		sk.Name = sk.Slug
	}
	if strings.TrimSpace(sk.Icon) == "" {
		sk.Icon = "⚡"
	}
	if strings.TrimSpace(sk.PromptTemplate) == "" {
		sk.PromptTemplate = "{{input}}"
	}
	if sk.AllowedTools == nil {
		sk.AllowedTools = []string{}
	}
	toolsJSON, _ := json.Marshal(sk.AllowedTools)
	return s.pool.QueryRow(ctx, `
		INSERT INTO skills (id, slug, name, description, icon, prompt_template, system_prompt, allowed_tools, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (slug) DO UPDATE SET
			name = EXCLUDED.name,
			description = EXCLUDED.description,
			icon = EXCLUDED.icon,
			prompt_template = EXCLUDED.prompt_template,
			system_prompt = EXCLUDED.system_prompt,
			allowed_tools = EXCLUDED.allowed_tools,
			enabled = EXCLUDED.enabled,
			updated_at = NOW()
		RETURNING id, created_at, updated_at
	`, sk.ID, sk.Slug, sk.Name, sk.Description, sk.Icon, sk.PromptTemplate, sk.SystemPrompt, toolsJSON, sk.Enabled).Scan(&sk.ID, &sk.CreatedAt, &sk.UpdatedAt)
}

func (s *Store) DeleteSkill(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM skills WHERE id = $1`, id)
	return err
}
