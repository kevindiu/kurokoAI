package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/harness"
	"github.com/kevindiu/kurokoAI/internal/notify"
	appruntime "github.com/kevindiu/kurokoAI/internal/runtime"
	"github.com/robfig/cron/v3"
)

// Scheduler manages per-topic Cron Jobs backed by PostgreSQL, supporting both
// `agent_prompt` (headless Harness turn) and `app_webhook` (HTTP call to the Topic's Go App).
type Scheduler struct {
	store    *db.Store
	harness  *harness.Harness
	runtime  *appruntime.Manager
	notifier *notify.Dispatcher
	parser   cron.Parser

	mu         sync.Mutex
	cron       *cron.Cron
	entries    map[uuid.UUID]cron.EntryID
	running    map[uuid.UUID]bool
	jobTimeout time.Duration
}

func New(store *db.Store, h *harness.Harness, rt *appruntime.Manager, notifier *notify.Dispatcher) *Scheduler {
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	return &Scheduler{
		store:      store,
		harness:    h,
		runtime:    rt,
		notifier:   notifier,
		parser:     parser,
		cron:       cron.New(cron.WithParser(parser)),
		entries:    make(map[uuid.UUID]cron.EntryID),
		running:    make(map[uuid.UUID]bool),
		jobTimeout: 3 * time.Minute,
	}
}

// SetJobTimeout hot-reloads the per-run timeout for scheduled Cron Jobs.
func (s *Scheduler) SetJobTimeout(seconds int) {
	if seconds <= 0 {
		return
	}
	s.mu.Lock()
	s.jobTimeout = time.Duration(seconds) * time.Second
	s.mu.Unlock()
}

// ValidateExpr verifies a standard 5-field cron expression or descriptor (@hourly, @daily, @every 30m)
// and returns the next scheduled run time.
func (s *Scheduler) ValidateExpr(expr string) (time.Time, error) {
	sched, err := s.parser.Parse(strings.TrimSpace(expr))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid cron expression %q: %w", expr, err)
	}
	return sched.Next(time.Now()), nil
}

// Start loads all enabled topic jobs and starts the background cron engine.
func (s *Scheduler) Start(ctx context.Context) error {
	if err := s.Reload(ctx); err != nil {
		return err
	}
	s.cron.Start()
	slog.Info("per-topic cron scheduler started")
	return nil
}

// Stop gracefully halts the scheduler.
func (s *Scheduler) Stop() {
	if s.cron != nil {
		ctx := s.cron.Stop()
		<-ctx.Done()
	}
}

// Reload synchronizes in-memory cron entries with PostgreSQL `topic_jobs`.
func (s *Scheduler) Reload(ctx context.Context) error {
	jobs, err := s.store.ListAllEnabledJobs(ctx)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for id, entryID := range s.entries {
		s.cron.Remove(entryID)
		delete(s.entries, id)
	}

	for _, job := range jobs {
		j := job
		entryID, err := s.cron.AddFunc(j.CronExpr, func() {
			_, _ = s.ExecuteJob(context.Background(), j.ID)
		})
		if err != nil {
			slog.Warn("skipping invalid cron job", "job", j.Name, "expr", j.CronExpr, "err", err)
			continue
		}
		s.entries[j.ID] = entryID
		next := s.cron.Entry(entryID).Next
		if !next.IsZero() {
			_ = s.store.UpdateJobScheduleMeta(ctx, j.ID, nil, &next, "")
		}
	}
	return nil
}

// ExecuteJob runs a TopicJob immediately (either scheduled or manually via Run Now),
// preventing overlapping runs and recording full output + duration in `topic_job_runs`.
func (s *Scheduler) ExecuteJob(ctx context.Context, jobID uuid.UUID) (*db.TopicJobRun, error) {
	s.mu.Lock()
	if s.running[jobID] {
		s.mu.Unlock()
		return nil, fmt.Errorf("job is already running")
	}
	s.running[jobID] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.running, jobID)
		s.mu.Unlock()
	}()

	job, err := s.store.GetTopicJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	topic, err := s.store.GetTopicByID(ctx, job.TopicID)
	if err != nil {
		return nil, err
	}

	run, err := s.store.StartJobRun(ctx, job.ID, job.TopicID)
	if err != nil {
		return nil, err
	}

	start := time.Now()
	s.mu.Lock()
	jt := s.jobTimeout
	s.mu.Unlock()
	if jt <= 0 {
		jt = 3 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, jt)
	defer cancel()

	var output string
	var execErr error

	switch job.ActionType {
	case "app_webhook":
		if topic.AppStatus != "ready" {
			execErr = fmt.Errorf("topic app is not ready (status=%s)", topic.AppStatus)
		} else {
			path := job.Payload
			if path == "" {
				path = "/_cron"
			}
			status, body, err := s.runtime.CallEndpoint(runCtx, topic, "POST", path, `{"source":"cron"}`)
			if err != nil {
				execErr = err
			} else if status >= 400 {
				execErr = fmt.Errorf("HTTP %d: %s", status, body)
			} else {
				output = fmt.Sprintf("HTTP %d\n%s", status, body)
				_ = s.store.NotifyTopicDB(runCtx, topic.AppDBName, "app_updated", "cron_webhook")
			}
		}
	default: // agent_prompt
		var buf strings.Builder
		tid := topic.ID
		execErr = s.harness.RunTurn(runCtx, harness.ChatRequest{
			TopicID: &tid,
			Message: fmt.Sprintf("[Scheduled Job: %s]\n%s", job.Name, job.Payload),
		}, func(ev harness.AGUIEvent) {
			if ev.Type == "text_delta" {
				if m, ok := ev.Payload.(map[string]string); ok {
					buf.WriteString(m["delta"])
				}
			}
		})
		output = buf.String()
	}

	durationMs := time.Since(start).Milliseconds()
	status := "success"
	if execErr != nil {
		status = "error"
		if output != "" {
			output += "\n\nError: " + execErr.Error()
		} else {
			output = execErr.Error()
		}
	}

	_ = s.store.FinishJobRun(context.Background(), run.ID, status, output, durationMs)

	now := time.Now()
	var nextPtr *time.Time
	if next, err := s.ValidateExpr(job.CronExpr); err == nil {
		nextPtr = &next
	}
	_ = s.store.UpdateJobScheduleMeta(context.Background(), job.ID, &now, nextPtr, status)

	run.Status = status
	run.Output = output
	run.DurationMs = durationMs
	run.FinishedAt = &now

	// Proactive Cron Notification (notify_on: "always" or "error")
	if s.notifier != nil && (job.NotifyOn == "always" || (job.NotifyOn == "error" && status == "error")) {
		link := ""
		if topic.AppStatus == "ready" {
			link = "/apps/" + topic.Slug + "/"
		}
		preview := output
		if len(preview) > 500 {
			preview = preview[:500] + "..."
		}
		title := fmt.Sprintf("[%s] %s (%s)", topic.Title, job.Name, status)
		_, _ = s.notifier.SendAll(context.Background(), title, preview, link)
	}

	return run, execErr
}
