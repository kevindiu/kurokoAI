package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
)

// Dispatcher fans out outbound push alerts to all enabled NotificationChannels
// (Telegram Bot, Discord Webhook, Slack Webhook, ntfy.sh, or Generic JSON Webhook).
type Dispatcher struct {
	cfg    *config.Config
	store  *db.Store
	client *http.Client
}

func NewDispatcher(cfg *config.Config, store *db.Store) *Dispatcher {
	return &Dispatcher{
		cfg:   cfg,
		store: store,
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// SendAll dispatches a notification to every enabled channel concurrently.
// linkPath can be a relative path like "/apps/tokyo-trip/" which is prefixed with PUBLIC_BASE_URL if set.
func (d *Dispatcher) SendAll(ctx context.Context, title, message, linkPath string) (int, error) {
	if d == nil || d.store == nil {
		return 0, nil
	}
	channels, err := d.store.ListNotificationChannels(ctx, true)
	if err != nil {
		return 0, err
	}
	fullLink := d.resolveLink(linkPath)

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		delivered int
		errs      []string
	)
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		c := ch
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := d.SendChannel(ctx, c, title, message, fullLink); err != nil {
				slog.Warn("notification delivery failed", "channel", c.Name, "kind", c.Kind, "err", err)
				mu.Lock()
				errs = append(errs, fmt.Sprintf("%s: %v", c.Name, err))
				mu.Unlock()
				return
			}
			mu.Lock()
			delivered++
			mu.Unlock()
		}()
	}
	wg.Wait()

	if delivered == 0 && len(errs) > 0 {
		return 0, fmt.Errorf("all notification channels failed: %s", strings.Join(errs, "; "))
	}
	return delivered, nil
}

// SendChannel sends one alert to a specific configured NotificationChannel.
func (d *Dispatcher) SendChannel(ctx context.Context, ch db.NotificationChannel, title, message, linkURL string) error {
	if title == "" {
		title = "kurokoAI"
	}
	bodyText := message
	if linkURL != "" {
		bodyText = fmt.Sprintf("%s\n\nOpen: %s", strings.TrimSpace(message), linkURL)
	}

	switch strings.ToLower(ch.Kind) {
	case "telegram":
		botToken := strings.TrimSpace(ch.Config["bot_token"])
		chatID := strings.TrimSpace(ch.Config["chat_id"])
		if botToken == "" || chatID == "" {
			return fmt.Errorf("telegram requires bot_token and chat_id")
		}
		endpoint := strings.TrimRight(ch.Config["api_base"], "/")
		if endpoint == "" {
			endpoint = "https://api.telegram.org"
		}
		url := fmt.Sprintf("%s/bot%s/sendMessage", endpoint, botToken)
		payload := map[string]any{
			"chat_id": chatID,
			"text":    fmt.Sprintf("🔔 %s\n\n%s", title, bodyText),
		}
		return d.postJSON(ctx, url, payload, nil)

	case "discord":
		webhookURL := strings.TrimSpace(ch.Config["webhook_url"])
		if webhookURL == "" {
			return fmt.Errorf("discord requires webhook_url")
		}
		payload := map[string]any{
			"content": fmt.Sprintf("**%s**\n%s", title, bodyText),
		}
		return d.postJSON(ctx, webhookURL, payload, nil)

	case "slack":
		webhookURL := strings.TrimSpace(ch.Config["webhook_url"])
		if webhookURL == "" {
			return fmt.Errorf("slack requires webhook_url")
		}
		payload := map[string]any{
			"text": fmt.Sprintf("*%s*\n%s", title, bodyText),
		}
		return d.postJSON(ctx, webhookURL, payload, nil)

	case "ntfy":
		topicURL := strings.TrimSpace(ch.Config["topic_url"])
		if topicURL == "" {
			return fmt.Errorf("ntfy requires topic_url (e.g. https://ntfy.sh/my-secret-topic)")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, topicURL, strings.NewReader(message))
		if err != nil {
			return err
		}
		req.Header.Set("Title", title)
		if linkURL != "" {
			req.Header.Set("Click", linkURL)
		}
		if tok := strings.TrimSpace(ch.Config["access_token"]); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		return d.do(req)

	case "webhook":
		webhookURL := strings.TrimSpace(ch.Config["webhook_url"])
		if webhookURL == "" {
			return fmt.Errorf("webhook requires webhook_url")
		}
		headers := map[string]string{}
		if tok := strings.TrimSpace(ch.Config["bearer_token"]); tok != "" {
			headers["Authorization"] = "Bearer " + tok
		}
		payload := map[string]any{
			"source":    "kurokoAI",
			"title":     title,
			"message":   message,
			"link":      linkURL,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}
		return d.postJSON(ctx, webhookURL, payload, headers)

	default:
		return fmt.Errorf("unsupported notification kind %q", ch.Kind)
	}
}

func (d *Dispatcher) postJSON(ctx context.Context, url string, payload any, headers map[string]string) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return d.do(req)
}

func (d *Dispatcher) do(req *http.Request) error {
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (d *Dispatcher) resolveLink(path string) string {
	if path == "" {
		return ""
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	if d.cfg != nil && d.cfg.PublicBaseURL != "" {
		return strings.TrimRight(d.cfg.PublicBaseURL, "/") + path
	}
	return path
}
