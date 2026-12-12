package appkit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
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

	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize()); err != nil {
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

// AskAI invokes the kurokoAI harness's controlled internal AI RPC so a Topic Web App
// can leverage AI capabilities (e.g., auto-categorize, summarize) without ever holding LLM API keys.
func (a *App) AskAI(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if a.harnessInternalURL == "" || a.appSlug == "" {
		return "", fmt.Errorf("harness internal AI RPC unavailable")
	}
	payload, err := json.Marshal(map[string]string{
		"slug":   a.appSlug,
		"system": systemPrompt,
		"prompt": userPrompt,
	})
	if err != nil {
		return "", err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, a.harnessInternalURL+"/internal/ai", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-Token", a.appToken)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("internal AI RPC status %d: %s", resp.StatusCode, string(raw))
	}
	var out struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if out.Error != "" {
		return "", fmt.Errorf("%s", out.Error)
	}
	return out.Text, nil
}

// Notify pushes a proactive alert (Telegram, Discord, Slack, ntfy, or Webhook) to the user
// via the harness's configured Notification Channels, automatically attaching this app's URL.
func (a *App) Notify(ctx context.Context, title, message string) error {
	if a.harnessInternalURL == "" || a.appSlug == "" {
		return fmt.Errorf("harness internal notify RPC unavailable")
	}
	payload, err := json.Marshal(map[string]string{
		"slug":    a.appSlug,
		"title":   title,
		"message": message,
	})
	if err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, a.harnessInternalURL+"/internal/notify", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-Token", a.appToken)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("notify RPC status %d: %s", resp.StatusCode, string(raw))
	}
	return nil
}

// PublishEvent emits an event onto kurokoAI's cross-topic Event Bus so any subscribed Topic Space
// (e.g. a budget tracker subscribed to a travel app's "expense.added" event) receives it automatically.
func (a *App) PublishEvent(ctx context.Context, eventType string, payload any) error {
	if a.harnessInternalURL == "" || a.appSlug == "" {
		return fmt.Errorf("harness internal event bus unavailable")
	}
	body, err := json.Marshal(map[string]any{
		"slug":       a.appSlug,
		"event_type": eventType,
		"payload":    payload,
	})
	if err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, a.harnessInternalURL+"/internal/event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-Token", a.appToken)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("event bus status %d: %s", resp.StatusCode, string(raw))
	}
	return nil
}
