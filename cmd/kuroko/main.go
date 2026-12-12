package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/kevindiu/kurokoAI/internal/builder"
	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/harness"
	"github.com/kevindiu/kurokoAI/internal/llm"
	mcpclient "github.com/kevindiu/kurokoAI/internal/mcp"
	"github.com/kevindiu/kurokoAI/internal/notify"
	appruntime "github.com/kevindiu/kurokoAI/internal/runtime"
	"github.com/kevindiu/kurokoAI/internal/scheduler"
	"github.com/kevindiu/kurokoAI/internal/server"
	"github.com/kevindiu/kurokoAI/internal/topic"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load configuration", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("failed to connect to PostgreSQL", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	runtimeSettings, err := store.LoadRuntimeSettings(ctx, cfg)
	if err != nil {
		slog.Warn("failed loading runtime settings, using defaults", "err", err)
	}

	llmRouter := llm.NewRouter(runtimeSettings)
	llmRouter.SetUsageHook(func(ev llm.UsageEvent) {
		go func() {
			_ = store.RecordLLMUsage(context.Background(), db.LLMUsage{
				TopicID:          ev.TopicID,
				Provider:         ev.Provider,
				Model:            ev.Model,
				Role:             ev.Role,
				PromptTokens:     ev.PromptTokens,
				CompletionTokens: ev.CompletionTokens,
				EstCostUSD:       ev.EstCostUSD,
				LatencyMs:        ev.LatencyMs,
			})
		}()
	})

	mcpMgr := mcpclient.NewManager()
	defer mcpMgr.CloseAll()

	if mcpServers, err := store.ListMCPServers(ctx); err == nil && len(mcpServers) > 0 {
		mcpMgr.Sync(ctx, mcpServers)
	}

	notifier := notify.NewDispatcher(cfg, store)

	procMgr := appruntime.NewManager(cfg, store)
	procMgr.UpdateParams(runtimeSettings.Runtime)
	procMgr.SetCircuitTrippedHook(func(slug string, crashCount int) {
		bgCtx := context.Background()
		var tid *uuid.UUID
		if t, err := store.GetTopicBySlug(bgCtx, slug); err == nil {
			id := t.ID
			tid = &id
		}
		_ = store.AddAuditLog(bgCtx, db.AuditLog{
			TopicID: tid,
			Actor:   "system",
			Action:  "runtime.circuit_tripped",
			Target:  slug,
			Detail:  "app crashed 3+ times in 60s; paused to protect host",
		})
		_, _ = notifier.SendAll(bgCtx, "Crash-Loop Alert: "+slug, "Topic app crashed 3 times within 60 seconds and was automatically paused.", "/apps/"+slug+"/")
	})
	defer procMgr.StopAll()

	topicRouter := topic.NewRouter(store, llmRouter)
	appBuilder := builder.New(cfg, store, llmRouter, procMgr)
	agentHarness := harness.New(cfg, store, llmRouter, topicRouter, appBuilder, procMgr, mcpMgr, notifier)

	sched := scheduler.New(store, agentHarness, procMgr, notifier)
	sched.SetJobTimeout(runtimeSettings.Runtime.CronJobTimeoutSec)
	agentHarness.SetJobsChangedHook(func(c context.Context) {
		_ = sched.Reload(c)
	})
	if err := sched.Start(ctx); err != nil {
		slog.Warn("cron scheduler failed to start", "err", err)
	}
	defer sched.Stop()

	srv := server.New(cfg, store, llmRouter, agentHarness, appBuilder, procMgr, mcpMgr, sched, notifier)

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		slog.Info("kurokoAI is ready",
			"version", config.Version,
			"commit", config.Commit,
			"addr", "http://localhost:"+cfg.Port,
			"pgvector", store.HasVector(),
			"data_dir", cfg.DataDir,
		)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http server failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down kurokoAI gracefully...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
	srv.WaitBackground(5 * time.Second)
}
