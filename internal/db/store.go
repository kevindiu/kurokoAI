package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/pgvector/pgvector-go"
)

// Store manages the main PostgreSQL 18 database (kuroko) and pgvector queries.
type Store struct {
	pool       *pgxpool.Pool
	adminDSN   string
	hasVector  bool
}

// Open connects to PostgreSQL using pgxpool and runs schema migrations.
func Open(ctx context.Context, dsn string) (*Store, error) {
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	poolCfg.MaxConns = 16
	poolCfg.MinConns = 2
	poolCfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}

	// Retry ping briefly on container cold startup
	var pingErr error
	for i := range 10 {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		pingErr = pool.Ping(pingCtx)
		cancel()
		if pingErr == nil {
			break
		}
		slog.Info("waiting for postgres...", "attempt", i+1, "err", pingErr)
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
	if pingErr != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres unreachable: %w", pingErr)
	}

	s := &Store{
		pool:     pool,
		adminDSN: dsn,
	}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return s, nil
}

// Pool exposes the underlying pgxpool for advanced operations.
func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}

// Close shuts down the connection pool.
func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

// HasVector reports whether pgvector extension is active.
func (s *Store) HasVector() bool {
	return s.hasVector
}

// Migrate creates required extensions and tables idempotently.
func (s *Store) Migrate(ctx context.Context) error {
	// Best-effort extensions
	if _, err := s.pool.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS pg_trgm`); err != nil {
		slog.Warn("pg_trgm extension unavailable", "err", err)
	}
	if _, err := s.pool.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
		slog.Warn("pgvector extension unavailable; falling back to text/LLM topic routing", "err", err)
		s.hasVector = false
	} else {
		s.hasVector = true
	}

	vectorCol := "TEXT"
	if s.hasVector {
		vectorCol = "vector"
	}

	ddl := fmt.Sprintf(`
	CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY,
		value JSONB NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE TABLE IF NOT EXISTS topics (
		id UUID PRIMARY KEY,
		slug TEXT UNIQUE NOT NULL,
		title TEXT NOT NULL,
		icon TEXT NOT NULL DEFAULT '💬',
		summary TEXT NOT NULL DEFAULT '',
		pinned BOOLEAN NOT NULL DEFAULT FALSE,
		archived BOOLEAN NOT NULL DEFAULT FALSE,
		app_status TEXT NOT NULL DEFAULT 'none',
		app_version INT NOT NULL DEFAULT 0,
		app_db_name TEXT NOT NULL DEFAULT '',
		app_db_role TEXT NOT NULL DEFAULT '',
		app_db_pass TEXT NOT NULL DEFAULT '',
		app_visibility TEXT NOT NULL DEFAULT 'private',
		share_token TEXT NOT NULL DEFAULT '',
		embedding %s,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE TABLE IF NOT EXISTS messages (
		id UUID PRIMARY KEY,
		topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		role TEXT NOT NULL,
		content TEXT NOT NULL DEFAULT '',
		tool_calls JSONB,
		tool_call_id TEXT NOT NULL DEFAULT '',
		meta JSONB,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_messages_topic_created ON messages(topic_id, created_at ASC);

	CREATE TABLE IF NOT EXISTS topic_memories (
		id UUID PRIMARY KEY,
		topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		kind TEXT NOT NULL,
		content TEXT NOT NULL,
		embedding %s,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_topic_memories_topic ON topic_memories(topic_id, created_at DESC);

	CREATE TABLE IF NOT EXISTS app_versions (
		id UUID PRIMARY KEY,
		topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		version INT NOT NULL,
		changelog TEXT NOT NULL DEFAULT '',
		build_log TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'ready',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_app_versions_topic ON app_versions(topic_id, version DESC);

	CREATE TABLE IF NOT EXISTS mcp_servers (
		id UUID PRIMARY KEY,
		name TEXT UNIQUE NOT NULL,
		transport TEXT NOT NULL DEFAULT 'stdio',
		command_or_url TEXT NOT NULL,
		args JSONB NOT NULL DEFAULT '[]'::jsonb,
		env JSONB NOT NULL DEFAULT '{}'::jsonb,
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE TABLE IF NOT EXISTS topic_files (
		id UUID PRIMARY KEY,
		topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		filename TEXT NOT NULL,
		mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
		size_bytes BIGINT NOT NULL DEFAULT 0,
		disk_path TEXT NOT NULL,
		summary TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_topic_files_topic ON topic_files(topic_id, created_at DESC);

	CREATE TABLE IF NOT EXISTS topic_jobs (
		id UUID PRIMARY KEY,
		topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		cron_expr TEXT NOT NULL,
		action_type TEXT NOT NULL DEFAULT 'agent_prompt',
		payload TEXT NOT NULL,
		notify_on TEXT NOT NULL DEFAULT 'none',
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		last_run_at TIMESTAMPTZ,
		next_run_at TIMESTAMPTZ,
		last_status TEXT NOT NULL DEFAULT 'idle',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	ALTER TABLE topic_jobs ADD COLUMN IF NOT EXISTS notify_on TEXT NOT NULL DEFAULT 'none';
	CREATE INDEX IF NOT EXISTS idx_topic_jobs_topic ON topic_jobs(topic_id, created_at ASC);

	CREATE TABLE IF NOT EXISTS topic_job_runs (
		id UUID PRIMARY KEY,
		job_id UUID NOT NULL REFERENCES topic_jobs(id) ON DELETE CASCADE,
		topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		status TEXT NOT NULL DEFAULT 'running',
		output TEXT NOT NULL DEFAULT '',
		duration_ms BIGINT NOT NULL DEFAULT 0,
		started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		finished_at TIMESTAMPTZ
	);
	CREATE INDEX IF NOT EXISTS idx_topic_job_runs_job ON topic_job_runs(job_id, started_at DESC);

	CREATE TABLE IF NOT EXISTS topic_secrets (
		id UUID PRIMARY KEY,
		topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		key TEXT NOT NULL,
		value_enc TEXT NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE(topic_id, key)
	);

	CREATE TABLE IF NOT EXISTS topic_webhooks (
		id UUID PRIMARY KEY,
		topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		token TEXT NOT NULL UNIQUE,
		action_type TEXT NOT NULL DEFAULT 'app_webhook',
		target_path TEXT NOT NULL DEFAULT '/_webhook',
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		trigger_count BIGINT NOT NULL DEFAULT 0,
		last_triggered_at TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_topic_webhooks_topic ON topic_webhooks(topic_id, created_at ASC);

	CREATE TABLE IF NOT EXISTS llm_usage (
		id UUID PRIMARY KEY,
		topic_id UUID REFERENCES topics(id) ON DELETE SET NULL,
		provider TEXT NOT NULL,
		model TEXT NOT NULL,
		role TEXT NOT NULL,
		prompt_tokens BIGINT NOT NULL DEFAULT 0,
		completion_tokens BIGINT NOT NULL DEFAULT 0,
		est_cost_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
		latency_ms BIGINT NOT NULL DEFAULT 0,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_llm_usage_created ON llm_usage(created_at DESC);

	CREATE TABLE IF NOT EXISTS notification_channels (
		id UUID PRIMARY KEY,
		name TEXT UNIQUE NOT NULL,
		kind TEXT NOT NULL,
		config_enc TEXT NOT NULL,
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE TABLE IF NOT EXISTS audit_logs (
		id UUID PRIMARY KEY,
		topic_id UUID REFERENCES topics(id) ON DELETE SET NULL,
		actor TEXT NOT NULL DEFAULT 'owner',
		action TEXT NOT NULL,
		target TEXT NOT NULL DEFAULT '',
		detail TEXT NOT NULL DEFAULT '',
		ip TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at DESC);

	CREATE TABLE IF NOT EXISTS topic_subscriptions (
		id UUID PRIMARY KEY,
		source_topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		event_type TEXT NOT NULL DEFAULT '*',
		target_topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		target_action TEXT NOT NULL DEFAULT 'app_webhook',
		target_payload TEXT NOT NULL DEFAULT '/_events',
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		delivery_count BIGINT NOT NULL DEFAULT 0,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_topic_subs_source ON topic_subscriptions(source_topic_id, event_type);

	CREATE TABLE IF NOT EXISTS topic_events (
		id UUID PRIMARY KEY,
		source_topic_id UUID NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
		event_type TEXT NOT NULL,
		payload JSONB NOT NULL DEFAULT '{}'::jsonb,
		delivered_count INT NOT NULL DEFAULT 0,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_topic_events_source ON topic_events(source_topic_id, created_at DESC);

	ALTER TABLE topic_memories ADD COLUMN IF NOT EXISTS pinned BOOLEAN NOT NULL DEFAULT FALSE;

	CREATE TABLE IF NOT EXISTS global_memories (
		id UUID PRIMARY KEY,
		category TEXT NOT NULL DEFAULT 'preference',
		content TEXT NOT NULL,
		pinned BOOLEAN NOT NULL DEFAULT FALSE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS idx_global_memories_order ON global_memories(pinned DESC, updated_at DESC);

	CREATE TABLE IF NOT EXISTS skills (
		id UUID PRIMARY KEY,
		slug TEXT UNIQUE NOT NULL,
		name TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		icon TEXT NOT NULL DEFAULT '⚡',
		prompt_template TEXT NOT NULL DEFAULT '{{input}}',
		system_prompt TEXT NOT NULL DEFAULT '',
		allowed_tools JSONB NOT NULL DEFAULT '[]'::jsonb,
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	`, vectorCol, vectorCol)

	if _, err := s.pool.Exec(ctx, ddl); err != nil {
		return err
	}
	s.seedDefaultSkills(ctx)
	return nil
}

// --- Settings ---

func (s *Store) LoadRuntimeSettings(ctx context.Context, bootstrap *config.Config) (config.RuntimeSettings, error) {
	defaults := config.DefaultRuntimeSettings(bootstrap)

	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = 'runtime'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = s.SaveRuntimeSettings(ctx, defaults)
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}

	var stored config.RuntimeSettings
	if err := json.Unmarshal(raw, &stored); err != nil {
		return defaults, err
	}
	stored = s.decryptSettings(stored)
	if len(stored.Providers) == 0 {
		stored.Providers = defaults.Providers
	}
	stored.Normalize(bootstrap)
	return stored, nil
}

func (s *Store) SaveRuntimeSettings(ctx context.Context, settings config.RuntimeSettings) error {
	encrypted, err := s.encryptSettings(settings)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(encrypted)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO settings (key, value, updated_at)
		VALUES ('runtime', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, raw)
	return err
}

// --- Topics ---

func (s *Store) CreateTopic(ctx context.Context, title, slug, icon, summary string) (*Topic, error) {
	id := uuid.New()
	if icon == "" {
		icon = "✨"
	}
	slug = SanitizeSlug(slug)
	if slug == "" {
		slug = "topic-" + id.String()[:8]
	}
	slug = s.ensureUniqueSlug(ctx, slug)
	shareToken := randomHex(16)

	t := &Topic{
		ID:            id,
		Slug:          slug,
		Title:         title,
		Icon:          icon,
		Summary:       summary,
		AppStatus:     "none",
		AppVisibility: "private",
		ShareToken:    shareToken,
	}

	err := s.pool.QueryRow(ctx, `
		INSERT INTO topics (id, slug, title, icon, summary, share_token)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at, updated_at
	`, t.ID, t.Slug, t.Title, t.Icon, t.Summary, t.ShareToken).Scan(&t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Store) ensureUniqueSlug(ctx context.Context, base string) string {
	candidate := base
	for i := 1; i <= 50; i++ {
		var exists bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM topics WHERE slug = $1)`, candidate).Scan(&exists)
		if err != nil || !exists {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, i+1)
	}
	return base + "-" + randomHex(3)
}

func (s *Store) ListTopics(ctx context.Context, includeArchived bool) ([]Topic, error) {
	query := `
		SELECT t.id, t.slug, t.title, t.icon, t.summary, t.pinned, t.archived,
		       t.app_status, t.app_version, t.app_db_name, t.app_db_role, t.app_db_pass,
		       t.app_visibility, t.share_token,
		       (SELECT COUNT(*) FROM messages m WHERE m.topic_id = t.id) AS msg_count,
		       t.created_at, t.updated_at
		FROM topics t
	`
	if !includeArchived {
		query += ` WHERE t.archived = FALSE `
	}
	query += ` ORDER BY t.pinned DESC, t.updated_at DESC `

	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var topics []Topic
	for rows.Next() {
		var t Topic
		if err := rows.Scan(
			&t.ID, &t.Slug, &t.Title, &t.Icon, &t.Summary, &t.Pinned, &t.Archived,
			&t.AppStatus, &t.AppVersion, &t.AppDBName, &t.AppDBRole, &t.AppDBPass,
			&t.AppVisibility, &t.ShareToken, &t.MessageCount, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		topics = append(topics, t)
	}
	if topics == nil {
		topics = []Topic{}
	}
	return topics, rows.Err()
}

func (s *Store) GetTopicByID(ctx context.Context, id uuid.UUID) (*Topic, error) {
	var t Topic
	err := s.pool.QueryRow(ctx, `
		SELECT t.id, t.slug, t.title, t.icon, t.summary, t.pinned, t.archived,
		       t.app_status, t.app_version, t.app_db_name, t.app_db_role, t.app_db_pass,
		       t.app_visibility, t.share_token,
		       (SELECT COUNT(*) FROM messages m WHERE m.topic_id = t.id),
		       t.created_at, t.updated_at
		FROM topics t WHERE t.id = $1
	`, id).Scan(
		&t.ID, &t.Slug, &t.Title, &t.Icon, &t.Summary, &t.Pinned, &t.Archived,
		&t.AppStatus, &t.AppVersion, &t.AppDBName, &t.AppDBRole, &t.AppDBPass,
		&t.AppVisibility, &t.ShareToken, &t.MessageCount, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) GetTopicBySlug(ctx context.Context, slug string) (*Topic, error) {
	var t Topic
	err := s.pool.QueryRow(ctx, `
		SELECT t.id, t.slug, t.title, t.icon, t.summary, t.pinned, t.archived,
		       t.app_status, t.app_version, t.app_db_name, t.app_db_role, t.app_db_pass,
		       t.app_visibility, t.share_token,
		       (SELECT COUNT(*) FROM messages m WHERE m.topic_id = t.id),
		       t.created_at, t.updated_at
		FROM topics t WHERE t.slug = $1
	`, slug).Scan(
		&t.ID, &t.Slug, &t.Title, &t.Icon, &t.Summary, &t.Pinned, &t.Archived,
		&t.AppStatus, &t.AppVersion, &t.AppDBName, &t.AppDBRole, &t.AppDBPass,
		&t.AppVisibility, &t.ShareToken, &t.MessageCount, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) UpdateTopicMeta(ctx context.Context, id uuid.UUID, title, icon, summary *string, pinned, archived *bool, visibility *string) (*Topic, error) {
	t, err := s.GetTopicByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if title != nil && *title != "" {
		t.Title = *title
	}
	if icon != nil && *icon != "" {
		t.Icon = *icon
	}
	if summary != nil {
		t.Summary = *summary
	}
	if pinned != nil {
		t.Pinned = *pinned
	}
	if archived != nil {
		t.Archived = *archived
	}
	if visibility != nil && (*visibility == "private" || *visibility == "shared") {
		t.AppVisibility = *visibility
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE topics
		SET title = $2, icon = $3, summary = $4, pinned = $5, archived = $6, app_visibility = $7, updated_at = NOW()
		WHERE id = $1
	`, t.ID, t.Title, t.Icon, t.Summary, t.Pinned, t.Archived, t.AppVisibility)
	if err != nil {
		return nil, err
	}
	return s.GetTopicByID(ctx, id)
}

func (s *Store) UpdateTopicAppState(ctx context.Context, id uuid.UUID, status string, version int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE topics SET app_status = $2, app_version = $3, updated_at = NOW() WHERE id = $1
	`, id, status, version)
	return err
}

func (s *Store) SaveTopicDBCreds(ctx context.Context, id uuid.UUID, dbName, dbRole, dbPass string) error {
	encPass, err := encryptSecret(s.encryptionKey(), dbPass)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE topics SET app_db_name = $2, app_db_role = $3, app_db_pass = $4, updated_at = NOW() WHERE id = $1
	`, id, dbName, dbRole, encPass)
	return err
}

func (s *Store) TouchTopic(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE topics SET updated_at = NOW() WHERE id = $1`, id)
	return err
}

func (s *Store) DeleteTopic(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM topics WHERE id = $1`, id)
	return err
}

// MergeTopics moves all messages and memories from sourceID into targetID, then deletes sourceID.
func (s *Store) MergeTopics(ctx context.Context, sourceID, targetID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `UPDATE messages SET topic_id = $1 WHERE topic_id = $2`, targetID, sourceID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE topic_memories SET topic_id = $1 WHERE topic_id = $2`, targetID, sourceID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE topic_files SET topic_id = $1 WHERE topic_id = $2`, targetID, sourceID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM topics WHERE id = $1`, sourceID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE topics SET updated_at = NOW() WHERE id = $1`, targetID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SplitTopic creates a new Topic Space and moves messages starting from fromMessageID (inclusive)
// from sourceTopicID into the new topic.
func (s *Store) SplitTopic(ctx context.Context, sourceTopicID, fromMessageID uuid.UUID, title, slug, icon, summary string) (*Topic, error) {
	if title == "" {
		title = "Split Topic"
	}
	newTopic, err := s.CreateTopic(ctx, title, slug, icon, summary)
	if err != nil {
		return nil, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		UPDATE messages
		SET topic_id = $1
		WHERE topic_id = $2
		  AND created_at >= (SELECT created_at FROM messages WHERE id = $3 AND topic_id = $2)
	`, newTopic.ID, sourceTopicID, fromMessageID)
	if err != nil {
		return nil, err
	}
	_, _ = tx.Exec(ctx, `UPDATE topics SET updated_at = NOW() WHERE id IN ($1, $2)`, sourceTopicID, newTopic.ID)
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetTopicByID(ctx, newTopic.ID)
}

func (s *Store) SaveTopicEmbedding(ctx context.Context, topicID uuid.UUID, vec []float32) error {
	if !s.hasVector || len(vec) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE topics SET embedding = $2 WHERE id = $1`, topicID, pgvector.NewVector(vec))
	return err
}

// SearchSimilarTopics finds top-K non-archived topics using pgvector cosine distance (falling back to recent topics).
func (s *Store) SearchSimilarTopics(ctx context.Context, queryVec []float32, limit int) ([]Topic, error) {
	if limit <= 0 {
		limit = 8
	}
	if s.hasVector && len(queryVec) > 0 {
		rows, err := s.pool.Query(ctx, `
			SELECT id, slug, title, icon, summary, pinned, archived,
			       app_status, app_version, app_db_name, app_db_role, app_db_pass,
			       app_visibility, share_token, 0, created_at, updated_at
			FROM topics
			WHERE archived = FALSE AND embedding IS NOT NULL AND vector_dims(embedding) = $2
			ORDER BY embedding <=> $1
			LIMIT $3
		`, pgvector.NewVector(queryVec), len(queryVec), limit)
		if err == nil {
			defer rows.Close()
			var out []Topic
			for rows.Next() {
				var t Topic
				if scanErr := rows.Scan(
					&t.ID, &t.Slug, &t.Title, &t.Icon, &t.Summary, &t.Pinned, &t.Archived,
					&t.AppStatus, &t.AppVersion, &t.AppDBName, &t.AppDBRole, &t.AppDBPass,
					&t.AppVisibility, &t.ShareToken, &t.MessageCount, &t.CreatedAt, &t.UpdatedAt,
				); scanErr == nil {
					out = append(out, t)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	// Fallback: return most recently updated active topics
	all, err := s.ListTopics(ctx, false)
	if err != nil {
		return nil, err
	}
	if len(all) > limit {
		return all[:limit], nil
	}
	return all, nil
}

// --- Messages ---

func (s *Store) AddMessage(ctx context.Context, msg *Message) error {
	if msg.ID == uuid.Nil {
		msg.ID = uuid.New()
	}
	var tcBytes []byte
	if len(msg.ToolCalls) > 0 {
		var err error
		tcBytes, err = json.Marshal(msg.ToolCalls)
		if err != nil {
			return err
		}
	}
	var metaBytes []byte
	if len(msg.Meta) > 0 {
		metaBytes = msg.Meta
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO messages (id, topic_id, role, content, tool_calls, tool_call_id, meta)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING created_at
	`, msg.ID, msg.TopicID, msg.Role, msg.Content, tcBytes, msg.ToolCallID, metaBytes).Scan(&msg.CreatedAt)
	if err != nil {
		return err
	}
	_ = s.TouchTopic(ctx, msg.TopicID)
	return nil
}

func (s *Store) ListMessages(ctx context.Context, topicID uuid.UUID, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, role, content, tool_calls, tool_call_id, meta, created_at
		FROM (
			SELECT id, topic_id, role, content, tool_calls, tool_call_id, meta, created_at
			FROM messages
			WHERE topic_id = $1
			ORDER BY created_at DESC
			LIMIT $2
		) sub
		ORDER BY created_at ASC
	`, topicID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var msgs []Message
	for rows.Next() {
		var m Message
		var tcRaw, metaRaw []byte
		if err := rows.Scan(&m.ID, &m.TopicID, &m.Role, &m.Content, &tcRaw, &m.ToolCallID, &metaRaw, &m.CreatedAt); err != nil {
			return nil, err
		}
		if len(tcRaw) > 0 {
			_ = json.Unmarshal(tcRaw, &m.ToolCalls)
		}
		if len(metaRaw) > 0 {
			m.Meta = metaRaw
		}
		msgs = append(msgs, m)
	}
	if msgs == nil {
		msgs = []Message{}
	}
	return msgs, rows.Err()
}

// --- Topic Memories ---

func (s *Store) AddMemory(ctx context.Context, topicID uuid.UUID, kind, content string, vec []float32) (*TopicMemory, error) {
	mem := &TopicMemory{
		ID:      uuid.New(),
		TopicID: topicID,
		Kind:    kind,
		Content: content,
	}
	var err error
	if s.hasVector && len(vec) > 0 {
		err = s.pool.QueryRow(ctx, `
			INSERT INTO topic_memories (id, topic_id, kind, content, embedding)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING created_at
		`, mem.ID, mem.TopicID, mem.Kind, mem.Content, pgvector.NewVector(vec)).Scan(&mem.CreatedAt)
	} else {
		err = s.pool.QueryRow(ctx, `
			INSERT INTO topic_memories (id, topic_id, kind, content)
			VALUES ($1, $2, $3, $4)
			RETURNING created_at
		`, mem.ID, mem.TopicID, mem.Kind, mem.Content).Scan(&mem.CreatedAt)
	}
	if err != nil {
		return nil, err
	}
	return mem, nil
}

func (s *Store) ListMemories(ctx context.Context, topicID uuid.UUID, limit int) ([]TopicMemory, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, kind, content, pinned, created_at
		FROM topic_memories
		WHERE topic_id = $1
		ORDER BY pinned DESC, created_at DESC
		LIMIT $2
	`, topicID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TopicMemory
	for rows.Next() {
		var m TopicMemory
		if err := rows.Scan(&m.ID, &m.TopicID, &m.Kind, &m.Content, &m.Pinned, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if out == nil {
		out = []TopicMemory{}
	}
	return out, rows.Err()
}

func (s *Store) SearchMemories(ctx context.Context, topicID uuid.UUID, query string, queryVec []float32, limit int) ([]TopicMemory, error) {
	if limit <= 0 {
		limit = 8
	}
	if s.hasVector && len(queryVec) > 0 {
		rows, err := s.pool.Query(ctx, `
			SELECT id, topic_id, kind, content, created_at
			FROM topic_memories
			WHERE topic_id = $1 AND embedding IS NOT NULL AND vector_dims(embedding) = $3
			ORDER BY embedding <=> $2
			LIMIT $4
		`, topicID, pgvector.NewVector(queryVec), len(queryVec), limit)
		if err == nil {
			defer rows.Close()
			var out []TopicMemory
			for rows.Next() {
				var m TopicMemory
				if scanErr := rows.Scan(&m.ID, &m.TopicID, &m.Kind, &m.Content, &m.CreatedAt); scanErr == nil {
					out = append(out, m)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, kind, content, created_at
		FROM topic_memories
		WHERE topic_id = $1 AND content ILIKE '%' || $2 || '%'
		ORDER BY created_at DESC
		LIMIT $3
	`, topicID, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicMemory
	for rows.Next() {
		var m TopicMemory
		if err := rows.Scan(&m.ID, &m.TopicID, &m.Kind, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// --- App Versions ---

func (s *Store) RecordAppVersion(ctx context.Context, topicID uuid.UUID, version int, changelog, buildLog, status string) (*AppVersion, error) {
	v := &AppVersion{
		ID:        uuid.New(),
		TopicID:   topicID,
		Version:   version,
		Changelog: changelog,
		BuildLog:  buildLog,
		Status:    status,
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO app_versions (id, topic_id, version, changelog, build_log, status)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at
	`, v.ID, v.TopicID, v.Version, v.Changelog, v.BuildLog, v.Status).Scan(&v.CreatedAt)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Store) ListAppVersions(ctx context.Context, topicID uuid.UUID) ([]AppVersion, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, version, changelog, build_log, status, created_at
		FROM app_versions
		WHERE topic_id = $1
		ORDER BY version DESC
	`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppVersion
	for rows.Next() {
		var v AppVersion
		if err := rows.Scan(&v.ID, &v.TopicID, &v.Version, &v.Changelog, &v.BuildLog, &v.Status, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if out == nil {
		out = []AppVersion{}
	}
	return out, rows.Err()
}

// --- MCP Servers ---

func (s *Store) ListMCPServers(ctx context.Context) ([]MCPServer, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, transport, command_or_url, args, env, enabled, created_at
		FROM mcp_servers ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MCPServer
	for rows.Next() {
		var srv MCPServer
		var argsRaw, envRaw []byte
		if err := rows.Scan(&srv.ID, &srv.Name, &srv.Transport, &srv.CommandOrURL, &argsRaw, &envRaw, &srv.Enabled, &srv.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(argsRaw, &srv.Args)
		_ = json.Unmarshal(envRaw, &srv.Env)
		if srv.Args == nil {
			srv.Args = []string{}
		}
		if srv.Env == nil {
			srv.Env = map[string]string{}
		}
		out = append(out, srv)
	}
	if out == nil {
		out = []MCPServer{}
	}
	return out, rows.Err()
}

func (s *Store) UpsertMCPServer(ctx context.Context, srv *MCPServer) error {
	if srv.ID == uuid.Nil {
		srv.ID = uuid.New()
	}
	if srv.Args == nil {
		srv.Args = []string{}
	}
	if srv.Env == nil {
		srv.Env = map[string]string{}
	}
	argsRaw, _ := json.Marshal(srv.Args)
	envRaw, _ := json.Marshal(srv.Env)
	return s.pool.QueryRow(ctx, `
		INSERT INTO mcp_servers (id, name, transport, command_or_url, args, env, enabled)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7)
		ON CONFLICT (name) DO UPDATE
		SET transport = EXCLUDED.transport,
		    command_or_url = EXCLUDED.command_or_url,
		    args = EXCLUDED.args,
		    env = EXCLUDED.env,
		    enabled = EXCLUDED.enabled
		RETURNING id, created_at
	`, srv.ID, srv.Name, srv.Transport, srv.CommandOrURL, argsRaw, envRaw, srv.Enabled).Scan(&srv.ID, &srv.CreatedAt)
}

func (s *Store) DeleteMCPServer(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM mcp_servers WHERE id = $1`, id)
	return err
}

// --- Topic Files ---

func (s *Store) AddTopicFile(ctx context.Context, f *TopicFile) error {
	if f.ID == uuid.Nil {
		f.ID = uuid.New()
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO topic_files (id, topic_id, filename, mime_type, size_bytes, disk_path, summary)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING created_at
	`, f.ID, f.TopicID, f.Filename, f.MimeType, f.SizeBytes, f.DiskPath, f.Summary).Scan(&f.CreatedAt)
}

func (s *Store) ListTopicFiles(ctx context.Context, topicID uuid.UUID) ([]TopicFile, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, filename, mime_type, size_bytes, disk_path, summary, created_at
		FROM topic_files WHERE topic_id = $1 ORDER BY created_at DESC
	`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicFile
	for rows.Next() {
		var f TopicFile
		if err := rows.Scan(&f.ID, &f.TopicID, &f.Filename, &f.MimeType, &f.SizeBytes, &f.DiskPath, &f.Summary, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if out == nil {
		out = []TopicFile{}
	}
	return out, rows.Err()
}

// --- Helpers ---

var slugRegexp = regexp.MustCompile(`[^a-z0-9-]+`)

// SanitizeSlug normalizes a string into a safe URL sub-path segment.
func SanitizeSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	s = slugRegexp.ReplaceAllString(s, "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	return s
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
