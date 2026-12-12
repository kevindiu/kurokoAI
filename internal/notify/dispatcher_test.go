package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kevindiu/kurokoAI/internal/config"
	"github.com/kevindiu/kurokoAI/internal/db"
)

func TestSendChannel_DiscordSlackNtfyTelegramWebhook(t *testing.T) {
	var lastPath, lastTitle, lastBody string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastTitle = r.Header.Get("Title")
		raw, _ := io.ReadAll(r.Body)
		lastBody = string(raw)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	d := NewDispatcher(&config.Config{PublicBaseURL: "https://kuroko.example.com"}, nil)
	ctx := context.Background()

	// 1. Telegram
	err := d.SendChannel(ctx, db.NotificationChannel{
		Kind:   "telegram",
		Config: map[string]string{"bot_token": "123:ABC", "chat_id": "999", "api_base": ts.URL},
	}, "Flight Alert", "Tokyo dropped to $299", "https://kuroko.example.com/apps/tokyo/")
	if err != nil {
		t.Fatalf("telegram failed: %v", err)
	}
	if lastPath != "/bot123:ABC/sendMessage" || !strings.Contains(lastBody, "Tokyo dropped") {
		t.Fatalf("unexpected telegram payload: path=%s body=%s", lastPath, lastBody)
	}

	// 2. Discord
	err = d.SendChannel(ctx, db.NotificationChannel{
		Kind:   "discord",
		Config: map[string]string{"webhook_url": ts.URL + "/discord"},
	}, "Budget", "80% spent", "")
	if err != nil {
		t.Fatalf("discord failed: %v", err)
	}
	var disc map[string]string
	_ = json.Unmarshal([]byte(lastBody), &disc)
	if !strings.Contains(disc["content"], "**Budget**") {
		t.Fatalf("unexpected discord payload: %s", lastBody)
	}

	// 3. ntfy
	err = d.SendChannel(ctx, db.NotificationChannel{
		Kind:   "ntfy",
		Config: map[string]string{"topic_url": ts.URL + "/my-topic"},
	}, "Cron Done", "Summary ready", "https://kuroko.example.com/apps/budget/")
	if err != nil {
		t.Fatalf("ntfy failed: %v", err)
	}
	if lastTitle != "Cron Done" || lastBody != "Summary ready" {
		t.Fatalf("unexpected ntfy: title=%q body=%q", lastTitle, lastBody)
	}

	// 4. Generic Webhook
	err = d.SendChannel(ctx, db.NotificationChannel{
		Kind:   "webhook",
		Config: map[string]string{"webhook_url": ts.URL + "/hook"},
	}, "Alert", "Hello", "")
	if err != nil {
		t.Fatalf("webhook failed: %v", err)
	}
	if !strings.Contains(lastBody, `"source":"kurokoAI"`) {
		t.Fatalf("unexpected webhook payload: %s", lastBody)
	}
}
