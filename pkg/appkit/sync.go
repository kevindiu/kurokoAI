package appkit

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
)

// EmitStateChange notifies the kurokoAI harness of a user interaction inside the Web App
// so the Chat Agent immediately knows about changes made in the UI.
func (a *App) EmitStateChange(ctx context.Context, summary string, payload any) {
	if a.harnessInternalURL == "" || a.appSlug == "" {
		return
	}
	body, err := json.Marshal(map[string]any{
		"slug":    a.appSlug,
		"summary": summary,
		"payload": payload,
	})
	if err != nil {
		return
	}
	go func() {
		reqCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, a.harnessInternalURL+"/internal/app-event", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-App-Token", a.appToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			slog.Debug("emit state change failed", "err", err)
			return
		}
		_ = resp.Body.Close()
	}()
}

// ListenNotify subscribes to a PostgreSQL LISTEN channel on the topic's isolated DB.
// Whenever the Chat Agent (or another tab) executes NOTIFY <channel>, onNotify is invoked.
func (a *App) ListenNotify(ctx context.Context, channel string, onNotify func(payload string)) error {
	if a.pool == nil {
		return nil
	}
	conn, err := a.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
		return err
	}
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		if n != nil && onNotify != nil {
			onNotify(n.Payload)
		}
	}
}
