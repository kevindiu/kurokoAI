//go:build integration

package db

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestPostgresTopicIsolationAndLifecycle verifies real PostgreSQL per-topic DB/Role/Schema
// isolation, encrypted credential storage, SplitTopic, MergeTopics, and DropTopicDB.
//
// Run with:
//   TEST_DATABASE_URL="postgres://kuroko:kuroko@127.0.0.1:5432/kuroko_test?sslmode=disable" \
//     go test -tags=integration -v ./internal/db
func TestPostgresTopicIsolationAndLifecycle(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatalf("Open(%s): %v", dsn, err)
	}
	defer store.Close()

	// 1. Create two topics and provision isolated PostgreSQL databases + least-privilege roles.
	suffix := randomHex(4)
	t1, err := store.CreateTopic(ctx, "Integration Alpha "+suffix, "int-alpha-"+suffix, "🧪", "alpha topic")
	if err != nil {
		t.Fatalf("CreateTopic alpha: %v", err)
	}
	t2, err := store.CreateTopic(ctx, "Integration Beta "+suffix, "int-beta-"+suffix, "🧪", "beta topic")
	if err != nil {
		t.Fatalf("CreateTopic beta: %v", err)
	}
	defer func() {
		_ = store.DropTopicDB(context.Background(), t1.AppDBName, t1.AppDBRole)
		_ = store.DropTopicDB(context.Background(), t2.AppDBName, t2.AppDBRole)
		_ = store.DeleteTopic(context.Background(), t1.ID)
		_ = store.DeleteTopic(context.Background(), t2.ID)
	}()

	creds1, err := store.ProvisionTopicDB(ctx, t1)
	if err != nil {
		t.Fatalf("ProvisionTopicDB(alpha): %v", err)
	}
	creds2, err := store.ProvisionTopicDB(ctx, t2)
	if err != nil {
		t.Fatalf("ProvisionTopicDB(beta): %v", err)
	}

	// Verify app_db_pass is stored encrypted at rest in the topics table.
	reloaded1, err := store.GetTopicByID(ctx, t1.ID)
	if err != nil {
		t.Fatalf("GetTopicByID(alpha): %v", err)
	}
	if !strings.HasPrefix(reloaded1.AppDBPass, "enc:") {
		t.Fatalf("expected app_db_pass to be encrypted at rest, got %q", reloaded1.AppDBPass)
	}
	creds1Again, err := store.ProvisionTopicDB(ctx, reloaded1)
	if err != nil || creds1Again.Pass != creds1.Pass {
		t.Fatalf("expected ProvisionTopicDB to decrypt stored password cleanly, err=%v", err)
	}

	// 2. Verify topic 1 role CAN connect to its own DB and create custom schemas + tables.
	conn1, err := pgx.Connect(ctx, creds1.DSN)
	if err != nil {
		t.Fatalf("topic 1 role failed connecting to its own DB: %v", err)
	}
	defer conn1.Close(ctx)
	if _, err := conn1.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS analytics; CREATE TABLE analytics.events (id SERIAL PRIMARY KEY, name TEXT); INSERT INTO analytics.events (name) VALUES ('ok')`); err != nil {
		t.Fatalf("topic 1 role should be able to create custom schemas/tables in its own DB: %v", err)
	}

	// 3. Verify ENGINE-LEVEL ISOLATION: topic 1 role MUST NOT be able to connect to main DB or topic 2 DB.
	mainDBName := extractDBName(dsn)
	if mainDBName != "" {
		mainAsTopic1, err := buildTopicDSN(dsn, creds1.Role, creds1.Pass, mainDBName)
		if err != nil {
			t.Fatalf("buildTopicDSN(main): %v", err)
		}
		if badConn, err := pgx.Connect(ctx, mainAsTopic1); err == nil {
			_ = badConn.Close(ctx)
			t.Fatalf("SECURITY VIOLATION: topic 1 role connected to main database %q", mainDBName)
		}
	}
	siblingAsTopic1, err := buildTopicDSN(dsn, creds1.Role, creds1.Pass, creds2.DBName)
	if err != nil {
		t.Fatalf("buildTopicDSN(sibling): %v", err)
	}
	if badConn, err := pgx.Connect(ctx, siblingAsTopic1); err == nil {
		_ = badConn.Close(ctx)
		t.Fatalf("SECURITY VIOLATION: topic 1 role connected to sibling topic database %q", creds2.DBName)
	}

	// 4. Test SplitTopic and MergeTopics message lifecycle.
	m1 := &Message{TopicID: t1.ID, Role: "user", Content: "first message"}
	if err := store.AddMessage(ctx, m1); err != nil {
		t.Fatalf("AddMessage 1: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	m2 := &Message{TopicID: t1.ID, Role: "assistant", Content: "second message"}
	if err := store.AddMessage(ctx, m2); err != nil {
		t.Fatalf("AddMessage 2: %v", err)
	}

	splitTopic, err := store.SplitTopic(ctx, t1.ID, m2.ID, "Split Child "+suffix, "int-split-"+suffix, "✂️", "split test")
	if err != nil {
		t.Fatalf("SplitTopic: %v", err)
	}
	defer func() { _ = store.DeleteTopic(context.Background(), splitTopic.ID) }()

	splitMsgs, err := store.ListMessages(ctx, splitTopic.ID, 10)
	if err != nil || len(splitMsgs) != 1 || splitMsgs[0].Content != "second message" {
		t.Fatalf("expected 1 message in split topic, got %d (err=%v)", len(splitMsgs), err)
	}

	if err := store.MergeTopics(ctx, splitTopic.ID, t2.ID); err != nil {
		t.Fatalf("MergeTopics: %v", err)
	}
	t2Msgs, err := store.ListMessages(ctx, t2.ID, 10)
	if err != nil || len(t2Msgs) != 1 || t2Msgs[0].Content != "second message" {
		t.Fatalf("expected merged message in topic 2, got %d (err=%v)", len(t2Msgs), err)
	}
}
