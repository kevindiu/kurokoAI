package db

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/kevindiu/kurokoAI/internal/config"
)

// --- Per-Topic Cron Jobs ---

func (s *Store) ListAllEnabledJobs(ctx context.Context) ([]TopicJob, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, name, cron_expr, action_type, payload, notify_on, enabled, last_run_at, next_run_at, last_status, created_at
		FROM topic_jobs WHERE enabled = TRUE ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobs(rows)
}

func (s *Store) ListTopicJobs(ctx context.Context, topicID uuid.UUID) ([]TopicJob, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, name, cron_expr, action_type, payload, notify_on, enabled, last_run_at, next_run_at, last_status, created_at
		FROM topic_jobs WHERE topic_id = $1 ORDER BY created_at ASC
	`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobs(rows)
}

func (s *Store) GetTopicJob(ctx context.Context, id uuid.UUID) (*TopicJob, error) {
	var j TopicJob
	err := s.pool.QueryRow(ctx, `
		SELECT id, topic_id, name, cron_expr, action_type, payload, notify_on, enabled, last_run_at, next_run_at, last_status, created_at
		FROM topic_jobs WHERE id = $1
	`, id).Scan(&j.ID, &j.TopicID, &j.Name, &j.CronExpr, &j.ActionType, &j.Payload, &j.NotifyOn, &j.Enabled, &j.LastRunAt, &j.NextRunAt, &j.LastStatus, &j.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (s *Store) CreateTopicJob(ctx context.Context, j *TopicJob) error {
	if j.ID == uuid.Nil {
		j.ID = uuid.New()
	}
	if j.ActionType == "" {
		j.ActionType = "agent_prompt"
	}
	if j.NotifyOn == "" {
		j.NotifyOn = "none"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO topic_jobs (id, topic_id, name, cron_expr, action_type, payload, notify_on, enabled, next_run_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING last_status, created_at
	`, j.ID, j.TopicID, j.Name, j.CronExpr, j.ActionType, j.Payload, j.NotifyOn, j.Enabled, j.NextRunAt).Scan(&j.LastStatus, &j.CreatedAt)
}

func (s *Store) UpdateTopicJob(ctx context.Context, j *TopicJob) error {
	if j.NotifyOn == "" {
		j.NotifyOn = "none"
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE topic_jobs
		SET name = $2, cron_expr = $3, action_type = $4, payload = $5, notify_on = $6, enabled = $7, next_run_at = $8
		WHERE id = $1
	`, j.ID, j.Name, j.CronExpr, j.ActionType, j.Payload, j.NotifyOn, j.Enabled, j.NextRunAt)
	return err
}

func (s *Store) UpdateJobScheduleMeta(ctx context.Context, id uuid.UUID, lastRunAt, nextRunAt *time.Time, lastStatus string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE topic_jobs
		SET last_run_at = COALESCE($2, last_run_at),
		    next_run_at = $3,
		    last_status = COALESCE(NULLIF($4, ''), last_status)
		WHERE id = $1
	`, id, lastRunAt, nextRunAt, lastStatus)
	return err
}

func (s *Store) DeleteTopicJob(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM topic_jobs WHERE id = $1`, id)
	return err
}

func (s *Store) StartJobRun(ctx context.Context, jobID, topicID uuid.UUID) (*TopicJobRun, error) {
	run := &TopicJobRun{
		ID:      uuid.New(),
		JobID:   jobID,
		TopicID: topicID,
		Status:  "running",
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO topic_job_runs (id, job_id, topic_id, status)
		VALUES ($1, $2, $3, 'running')
		RETURNING started_at
	`, run.ID, run.JobID, run.TopicID).Scan(&run.StartedAt)
	return run, err
}

func (s *Store) FinishJobRun(ctx context.Context, runID uuid.UUID, status, output string, durationMs int64) error {
	if len(output) > 16*1024 {
		output = output[:16*1024] + "...(truncated)"
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE topic_job_runs
		SET status = $2, output = $3, duration_ms = $4, finished_at = NOW()
		WHERE id = $1
	`, runID, status, output, durationMs)
	return err
}

func (s *Store) ListJobRuns(ctx context.Context, jobID uuid.UUID, limit int) ([]TopicJobRun, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, job_id, topic_id, status, output, duration_ms, started_at, finished_at
		FROM topic_job_runs WHERE job_id = $1 ORDER BY started_at DESC LIMIT $2
	`, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicJobRun
	for rows.Next() {
		var r TopicJobRun
		if err := rows.Scan(&r.ID, &r.JobID, &r.TopicID, &r.Status, &r.Output, &r.DurationMs, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if out == nil {
		out = []TopicJobRun{}
	}
	return out, rows.Err()
}

func scanJobs(rows pgx.Rows) ([]TopicJob, error) {
	var out []TopicJob
	for rows.Next() {
		var j TopicJob
		if err := rows.Scan(&j.ID, &j.TopicID, &j.Name, &j.CronExpr, &j.ActionType, &j.Payload, &j.NotifyOn, &j.Enabled, &j.LastRunAt, &j.NextRunAt, &j.LastStatus, &j.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	if out == nil {
		out = []TopicJob{}
	}
	return out, rows.Err()
}

// --- Per-Topic Encrypted Secrets Vault ---

func (s *Store) UpsertTopicSecret(ctx context.Context, topicID uuid.UUID, key, plainValue string) error {
	key = sanitizeEnvKey(key)
	if key == "" {
		return fmt.Errorf("invalid secret key")
	}
	enc, err := encryptSecret(s.encryptionKey(), plainValue)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO topic_secrets (id, topic_id, key, value_enc, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (topic_id, key) DO UPDATE SET value_enc = EXCLUDED.value_enc, updated_at = NOW()
	`, uuid.New(), topicID, key, enc)
	return err
}

func (s *Store) ListTopicSecrets(ctx context.Context, topicID uuid.UUID, decrypt bool) ([]TopicSecret, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, key, value_enc, updated_at
		FROM topic_secrets WHERE topic_id = $1 ORDER BY key ASC
	`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	encKey := s.encryptionKey()
	var out []TopicSecret
	for rows.Next() {
		var sec TopicSecret
		var encVal string
		if err := rows.Scan(&sec.ID, &sec.TopicID, &sec.Key, &encVal, &sec.UpdatedAt); err != nil {
			return nil, err
		}
		plain, err := decryptSecret(encKey, encVal)
		if err == nil {
			if decrypt {
				sec.Value = plain
			} else {
				sec.Value = config.MaskSecret(plain)
			}
		}
		out = append(out, sec)
	}
	if out == nil {
		out = []TopicSecret{}
	}
	return out, rows.Err()
}

func (s *Store) DeleteTopicSecret(ctx context.Context, topicID uuid.UUID, key string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM topic_secrets WHERE topic_id = $1 AND key = $2`, topicID, key)
	return err
}

func sanitizeEnvKey(k string) string {
	k = strings.ToUpper(strings.TrimSpace(k))
	var b strings.Builder
	for _, r := range k {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

// --- Per-Topic Inbound Webhooks (/hooks/{slug}/{token}) ---

func (s *Store) CreateTopicWebhook(ctx context.Context, topicID uuid.UUID, name, actionType, targetPath string) (*TopicWebhook, error) {
	if actionType == "" {
		actionType = "app_webhook"
	}
	if targetPath == "" {
		targetPath = "/_webhook"
	}
	wh := &TopicWebhook{
		ID:         uuid.New(),
		TopicID:    topicID,
		Name:       name,
		Token:      "wh_" + randomHex(16),
		ActionType: actionType,
		TargetPath: targetPath,
		Enabled:    true,
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO topic_webhooks (id, topic_id, name, token, action_type, target_path, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING created_at
	`, wh.ID, wh.TopicID, wh.Name, wh.Token, wh.ActionType, wh.TargetPath, wh.Enabled).Scan(&wh.CreatedAt)
	return wh, err
}

func (s *Store) ListTopicWebhooks(ctx context.Context, topicID uuid.UUID) ([]TopicWebhook, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, topic_id, name, token, action_type, target_path, enabled, trigger_count, last_triggered_at, created_at
		FROM topic_webhooks WHERE topic_id = $1 ORDER BY created_at ASC
	`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicWebhook
	for rows.Next() {
		var w TopicWebhook
		if err := rows.Scan(&w.ID, &w.TopicID, &w.Name, &w.Token, &w.ActionType, &w.TargetPath, &w.Enabled, &w.TriggerCount, &w.LastTriggeredAt, &w.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	if out == nil {
		out = []TopicWebhook{}
	}
	return out, rows.Err()
}

func (s *Store) FindWebhookByToken(ctx context.Context, topicID uuid.UUID, token string) (*TopicWebhook, error) {
	var w TopicWebhook
	err := s.pool.QueryRow(ctx, `
		SELECT id, topic_id, name, token, action_type, target_path, enabled, trigger_count, last_triggered_at, created_at
		FROM topic_webhooks WHERE topic_id = $1 AND token = $2 AND enabled = TRUE
	`, topicID, token).Scan(&w.ID, &w.TopicID, &w.Name, &w.Token, &w.ActionType, &w.TargetPath, &w.Enabled, &w.TriggerCount, &w.LastTriggeredAt, &w.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &w, nil
}

func (s *Store) MarkWebhookTriggered(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE topic_webhooks SET trigger_count = trigger_count + 1, last_triggered_at = NOW() WHERE id = $1
	`, id)
	return err
}

func (s *Store) DeleteTopicWebhook(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM topic_webhooks WHERE id = $1`, id)
	return err
}

// --- LLM Token & Cost Usage Ledger ---

func (s *Store) RecordLLMUsage(ctx context.Context, u LLMUsage) error {
	if u.ID == uuid.Nil {
		u.ID = uuid.New()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO llm_usage (id, topic_id, provider, model, role, prompt_tokens, completion_tokens, est_cost_usd, latency_ms)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, u.ID, u.TopicID, u.Provider, u.Model, u.Role, u.PromptTokens, u.CompletionTokens, u.EstCostUSD, u.LatencyMs)
	return err
}

func (s *Store) GetUsageSummary(ctx context.Context, topicID *uuid.UUID, days int) (*UsageSummary, error) {
	if days <= 0 {
		days = 30
	}
	since := time.Now().AddDate(0, 0, -days)
	sum := &UsageSummary{
		ByModel: []ModelUsageRow{},
		ByTopic: []TopicUsageRow{},
	}

	where := `WHERE created_at >= $1`
	args := []any{since}
	if topicID != nil {
		where += ` AND topic_id = $2`
		args = append(args, *topicID)
	}

	_ = s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0),
		       COALESCE(SUM(est_cost_usd),0), COUNT(*)
		FROM llm_usage `+where, args...,
	).Scan(&sum.TotalPromptTokens, &sum.TotalCompletionTokens, &sum.TotalEstCostUSD, &sum.TotalCalls)

	rows, err := s.pool.Query(ctx, `
		SELECT provider, model, COUNT(*), COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(est_cost_usd),0)
		FROM llm_usage `+where+`
		GROUP BY provider, model ORDER BY SUM(est_cost_usd) DESC, COUNT(*) DESC LIMIT 20
	`, args...)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var r ModelUsageRow
			if rows.Scan(&r.Provider, &r.Model, &r.Calls, &r.PromptTokens, &r.CompletionTokens, &r.EstCostUSD) == nil {
				sum.ByModel = append(sum.ByModel, r)
			}
		}
	}

	if topicID == nil {
		tRows, err := s.pool.Query(ctx, `
			SELECT COALESCE(u.topic_id::text, ''), COALESCE(t.title, 'System / Router'),
			       COUNT(*), COALESCE(SUM(u.prompt_tokens),0), COALESCE(SUM(u.completion_tokens),0), COALESCE(SUM(u.est_cost_usd),0)
			FROM llm_usage u
			LEFT JOIN topics t ON t.id = u.topic_id
			WHERE u.created_at >= $1
			GROUP BY u.topic_id, t.title
			ORDER BY SUM(u.est_cost_usd) DESC, COUNT(*) DESC LIMIT 20
		`, since)
		if err == nil {
			defer tRows.Close()
			for tRows.Next() {
				var r TopicUsageRow
				if tRows.Scan(&r.TopicID, &r.TopicTitle, &r.Calls, &r.PromptTokens, &r.CompletionTokens, &r.EstCostUSD) == nil {
					sum.ByTopic = append(sum.ByTopic, r)
				}
			}
		}
	}

	return sum, nil
}

// --- SQL Playground & Data Export (CSV / JSON) ---

// ExecuteTopicDBSQL runs a query against a topic's isolated PostgreSQL DB using default limits.
func (s *Store) ExecuteTopicDBSQL(ctx context.Context, dbName, sqlQuery string, allowWrite bool) ([]string, [][]any, int64, error) {
	return s.ExecuteTopicDBSQLWithLimits(ctx, dbName, sqlQuery, allowWrite, 8, 250)
}

// ExecuteTopicDBSQLWithLimits runs a query against a topic's isolated PostgreSQL DB with configurable timeout and row cap.
func (s *Store) ExecuteTopicDBSQLWithLimits(ctx context.Context, dbName, sqlQuery string, allowWrite bool, timeoutSec, maxRows int) ([]string, [][]any, int64, error) {
	if dbName == "" {
		return nil, nil, 0, fmt.Errorf("topic has no provisioned database")
	}
	if timeoutSec <= 0 {
		timeoutSec = 8
	}
	if maxRows <= 0 {
		maxRows = 250
	}
	dsn, err := replaceDBName(s.adminDSN, dbName)
	if err != nil {
		return nil, nil, 0, err
	}
	connCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	conn, err := pgx.Connect(connCtx, dsn)
	if err != nil {
		return nil, nil, 0, err
	}
	defer conn.Close(context.Background())

	txOpts := pgx.TxOptions{AccessMode: pgx.ReadOnly}
	if allowWrite {
		txOpts.AccessMode = pgx.ReadWrite
	}
	tx, err := conn.BeginTx(connCtx, txOpts)
	if err != nil {
		return nil, nil, 0, err
	}
	defer tx.Rollback(connCtx)

	rows, err := tx.Query(connCtx, sqlQuery)
	if err != nil {
		return nil, nil, 0, err
	}
	fields := rows.FieldDescriptions()
	cols := make([]string, len(fields))
	for i, fd := range fields {
		cols[i] = string(fd.Name)
	}
	var data [][]any
	for rows.Next() {
		if len(data) >= maxRows {
			break
		}
		vals, err := rows.Values()
		if err != nil {
			rows.Close()
			return nil, nil, 0, err
		}
		data = append(data, vals)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, 0, err
	}
	affected := rows.CommandTag().RowsAffected()
	if allowWrite {
		if err := tx.Commit(connCtx); err != nil {
			return nil, nil, 0, err
		}
	}
	if data == nil {
		data = [][]any{}
	}
	return cols, data, affected, nil
}

// ExportTopicData streams all tables (or a specific table) from a topic's PostgreSQL DB as JSON or CSV.
func (s *Store) ExportTopicData(ctx context.Context, dbName, format, schemaName, tableName string, w io.Writer) error {
	tables, err := s.InspectTopicDB(ctx, dbName)
	if err != nil {
		return err
	}
	if format == "csv" {
		if tableName == "" && len(tables) > 0 {
			schemaName = tables[0].Schema
			tableName = tables[0].Table
		}
		if tableName == "" {
			return fmt.Errorf("no tables available to export")
		}
		if schemaName == "" {
			schemaName = "public"
		}
		q := fmt.Sprintf("SELECT * FROM %s.%s LIMIT 10000", pgx.Identifier{schemaName}.Sanitize(), pgx.Identifier{tableName}.Sanitize())
		cols, rows, _, err := s.ExecuteTopicDBSQL(ctx, dbName, q, false)
		if err != nil {
			return err
		}
		cw := csv.NewWriter(w)
		_ = cw.Write(cols)
		for _, r := range rows {
			rec := make([]string, len(r))
			for i, v := range r {
				if v == nil {
					rec[i] = ""
				} else {
					rec[i] = fmt.Sprint(v)
				}
			}
			_ = cw.Write(rec)
		}
		cw.Flush()
		return cw.Error()
	}

	// Default: full database JSON export across all tables
	bundle := map[string]any{}
	for _, t := range tables {
		if tableName != "" && t.Table != tableName {
			continue
		}
		q := fmt.Sprintf("SELECT * FROM %s.%s LIMIT 5000", pgx.Identifier{t.Schema}.Sanitize(), pgx.Identifier{t.Table}.Sanitize())
		rows, err := s.QueryTopicDBReadOnly(ctx, dbName, q)
		if err == nil {
			bundle[t.Schema+"."+t.Table] = rows
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(bundle)
}

// --- Outbound Notification Channels (AES-GCM Encrypted) ---

func (s *Store) UpsertNotificationChannel(ctx context.Context, ch *NotificationChannel) error {
	if ch.ID == uuid.Nil {
		ch.ID = uuid.New()
	}
	if ch.Config == nil {
		ch.Config = map[string]string{}
	}
	// Preserve previously saved masked secret fields if user didn't retype them
	if prev, err := s.FindNotificationChannelByName(ctx, ch.Name); err == nil && prev != nil {
		for k, v := range ch.Config {
			if strings.Contains(v, "••••") {
				if oldVal, ok := prev.Config[k]; ok {
					ch.Config[k] = oldVal
				}
			}
		}
	}
	rawCfg, err := json.Marshal(ch.Config)
	if err != nil {
		return err
	}
	encCfg, err := encryptSecret(s.encryptionKey(), string(rawCfg))
	if err != nil {
		return err
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO notification_channels (id, name, kind, config_enc, enabled)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (name) DO UPDATE
		SET kind = EXCLUDED.kind, config_enc = EXCLUDED.config_enc, enabled = EXCLUDED.enabled
		RETURNING id, created_at
	`, ch.ID, ch.Name, ch.Kind, encCfg, ch.Enabled).Scan(&ch.ID, &ch.CreatedAt)
}

func (s *Store) FindNotificationChannelByName(ctx context.Context, name string) (*NotificationChannel, error) {
	var ch NotificationChannel
	var encCfg string
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, kind, config_enc, enabled, created_at
		FROM notification_channels WHERE name = $1
	`, name).Scan(&ch.ID, &ch.Name, &ch.Kind, &encCfg, &ch.Enabled, &ch.CreatedAt)
	if err != nil {
		return nil, err
	}
	if dec, err := decryptSecret(s.encryptionKey(), encCfg); err == nil {
		_ = json.Unmarshal([]byte(dec), &ch.Config)
	}
	if ch.Config == nil {
		ch.Config = map[string]string{}
	}
	return &ch, nil
}

func (s *Store) ListNotificationChannels(ctx context.Context, decrypt bool) ([]NotificationChannel, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, kind, config_enc, enabled, created_at
		FROM notification_channels ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	key := s.encryptionKey()
	var out []NotificationChannel
	for rows.Next() {
		var ch NotificationChannel
		var encCfg string
		if err := rows.Scan(&ch.ID, &ch.Name, &ch.Kind, &encCfg, &ch.Enabled, &ch.CreatedAt); err != nil {
			return nil, err
		}
		cfgMap := map[string]string{}
		if dec, err := decryptSecret(key, encCfg); err == nil {
			_ = json.Unmarshal([]byte(dec), &cfgMap)
		}
		if !decrypt {
			for k, v := range cfgMap {
				lk := strings.ToLower(k)
				if strings.Contains(lk, "token") || strings.Contains(lk, "secret") || strings.Contains(lk, "webhook") || strings.Contains(lk, "password") {
					cfgMap[k] = config.MaskSecret(v)
				}
			}
		}
		ch.Config = cfgMap
		out = append(out, ch)
	}
	if out == nil {
		out = []NotificationChannel{}
	}
	return out, rows.Err()
}

func (s *Store) DeleteNotificationChannel(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM notification_channels WHERE id = $1`, id)
	return err
}

// --- Security Audit Log ---

func (s *Store) AddAuditLog(ctx context.Context, entry AuditLog) error {
	if entry.ID == uuid.Nil {
		entry.ID = uuid.New()
	}
	if entry.Actor == "" {
		entry.Actor = "owner"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO audit_logs (id, topic_id, actor, action, target, detail, ip)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, entry.ID, entry.TopicID, entry.Actor, entry.Action, entry.Target, entry.Detail, entry.IP)
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, topicID *uuid.UUID, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var (
		rows pgx.Rows
		err  error
	)
	if topicID != nil {
		rows, err = s.pool.Query(ctx, `
			SELECT id, topic_id, actor, action, target, detail, ip, created_at
			FROM audit_logs WHERE topic_id = $1 ORDER BY created_at DESC LIMIT $2
		`, *topicID, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, topic_id, actor, action, target, detail, ip, created_at
			FROM audit_logs ORDER BY created_at DESC LIMIT $1
		`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AuditLog
	for rows.Next() {
		var a AuditLog
		if err := rows.Scan(&a.ID, &a.TopicID, &a.Actor, &a.Action, &a.Target, &a.Detail, &a.IP, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if out == nil {
		out = []AuditLog{}
	}
	return out, rows.Err()
}

// --- Fleet Metrics Helpers ---

// DatabaseSizesBytes returns a map of PostgreSQL database name -> size in bytes via pg_database_size.
func (s *Store) DatabaseSizesBytes(ctx context.Context) map[string]int64 {
	out := map[string]int64{}
	rows, err := s.pool.Query(ctx, `SELECT datname, pg_database_size(datname) FROM pg_database WHERE datistemplate = FALSE`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var size int64
		if rows.Scan(&name, &size) == nil {
			out[name] = size
		}
	}
	return out
}

// TopicJobCounts returns map[topic_id]enabled_job_count for the Fleet Dashboard.
func (s *Store) TopicJobCounts(ctx context.Context) map[uuid.UUID]int {
	out := map[uuid.UUID]int{}
	rows, err := s.pool.Query(ctx, `SELECT topic_id, COUNT(*) FROM topic_jobs WHERE enabled = TRUE GROUP BY topic_id`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var n int
		if rows.Scan(&id, &n) == nil {
			out[id] = n
		}
	}
	return out
}

// TopicWebhookTriggerCounts returns map[topic_id]total_webhook_triggers for the Fleet Dashboard.
func (s *Store) TopicWebhookTriggerCounts(ctx context.Context) map[uuid.UUID]int64 {
	out := map[uuid.UUID]int64{}
	rows, err := s.pool.Query(ctx, `SELECT topic_id, COALESCE(SUM(trigger_count), 0) FROM topic_webhooks GROUP BY topic_id`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var n int64
		if rows.Scan(&id, &n) == nil {
			out[id] = n
		}
	}
	return out
}

// --- Cross-Topic Event Bus ---

func (s *Store) CreateSubscription(ctx context.Context, sub *TopicSubscription) error {
	if sub.ID == uuid.Nil {
		sub.ID = uuid.New()
	}
	if sub.EventType == "" {
		sub.EventType = "*"
	}
	if sub.TargetAction == "" {
		sub.TargetAction = "app_webhook"
	}
	if sub.TargetPayload == "" {
		sub.TargetPayload = "/_events"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO topic_subscriptions (id, source_topic_id, event_type, target_topic_id, target_action, target_payload, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING created_at
	`, sub.ID, sub.SourceTopicID, sub.EventType, sub.TargetTopicID, sub.TargetAction, sub.TargetPayload, sub.Enabled).Scan(&sub.CreatedAt)
}

func (s *Store) ListSubscriptionsForTopic(ctx context.Context, topicID uuid.UUID) ([]TopicSubscription, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.source_topic_id, src.slug, s.event_type, s.target_topic_id, tgt.slug,
		       s.target_action, s.target_payload, s.enabled, s.delivery_count, s.created_at
		FROM topic_subscriptions s
		JOIN topics src ON src.id = s.source_topic_id
		JOIN topics tgt ON tgt.id = s.target_topic_id
		WHERE s.source_topic_id = $1 OR s.target_topic_id = $1
		ORDER BY s.created_at DESC
	`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicSubscription
	for rows.Next() {
		var sub TopicSubscription
		if err := rows.Scan(
			&sub.ID, &sub.SourceTopicID, &sub.SourceTopicSlug, &sub.EventType,
			&sub.TargetTopicID, &sub.TargetTopicSlug, &sub.TargetAction,
			&sub.TargetPayload, &sub.Enabled, &sub.DeliveryCount, &sub.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	if out == nil {
		out = []TopicSubscription{}
	}
	return out, rows.Err()
}

func (s *Store) MatchingSubscriptions(ctx context.Context, sourceTopicID uuid.UUID, eventType string) ([]TopicSubscription, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.source_topic_id, src.slug, s.event_type, s.target_topic_id, tgt.slug,
		       s.target_action, s.target_payload, s.enabled, s.delivery_count, s.created_at
		FROM topic_subscriptions s
		JOIN topics src ON src.id = s.source_topic_id
		JOIN topics tgt ON tgt.id = s.target_topic_id
		WHERE s.source_topic_id = $1 AND s.enabled = TRUE AND (s.event_type = '*' OR s.event_type = $2)
	`, sourceTopicID, eventType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicSubscription
	for rows.Next() {
		var sub TopicSubscription
		if err := rows.Scan(
			&sub.ID, &sub.SourceTopicID, &sub.SourceTopicSlug, &sub.EventType,
			&sub.TargetTopicID, &sub.TargetTopicSlug, &sub.TargetAction,
			&sub.TargetPayload, &sub.Enabled, &sub.DeliveryCount, &sub.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *Store) IncrementSubscriptionDelivery(ctx context.Context, subID uuid.UUID) {
	_, _ = s.pool.Exec(ctx, `UPDATE topic_subscriptions SET delivery_count = delivery_count + 1 WHERE id = $1`, subID)
}

func (s *Store) DeleteSubscription(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM topic_subscriptions WHERE id = $1`, id)
	return err
}

func (s *Store) RecordTopicEvent(ctx context.Context, sourceTopicID uuid.UUID, eventType string, payload json.RawMessage, delivered int) (*TopicEvent, error) {
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	ev := &TopicEvent{
		ID:             uuid.New(),
		SourceTopicID:  sourceTopicID,
		EventType:      eventType,
		Payload:        payload,
		DeliveredCount: delivered,
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO topic_events (id, source_topic_id, event_type, payload, delivered_count)
		VALUES ($1, $2, $3, $4::jsonb, $5)
		RETURNING created_at
	`, ev.ID, ev.SourceTopicID, ev.EventType, ev.Payload, ev.DeliveredCount).Scan(&ev.CreatedAt)
	return ev, err
}

func (s *Store) ListTopicEvents(ctx context.Context, topicID uuid.UUID, limit int) ([]TopicEvent, error) {
	if limit <= 0 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, source_topic_id, event_type, payload, delivered_count, created_at
		FROM topic_events WHERE source_topic_id = $1 ORDER BY created_at DESC LIMIT $2
	`, topicID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicEvent
	for rows.Next() {
		var ev TopicEvent
		if err := rows.Scan(&ev.ID, &ev.SourceTopicID, &ev.EventType, &ev.Payload, &ev.DeliveredCount, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	if out == nil {
		out = []TopicEvent{}
	}
	return out, rows.Err()
}
