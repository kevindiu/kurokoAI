package db

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProvisionTopicDB creates an isolated PostgreSQL database and least-privilege role for a Topic Space.
// Inside its own database, the generated Go Topic App can create arbitrary schemas, tables, JSONB, FTS,
// pgvector columns, and LISTEN/NOTIFY channels, while remaining strictly blocked from the main harness DB
// and all sibling topic databases.
func (s *Store) ProvisionTopicDB(ctx context.Context, topic *Topic) (*TopicDBCredentials, error) {
	if topic.AppDBName != "" && topic.AppDBRole != "" && topic.AppDBPass != "" {
		plainPass, err := decryptSecret(s.encryptionKey(), topic.AppDBPass)
		if err != nil {
			return nil, fmt.Errorf("decrypt topic db password: %w", err)
		}
		dsn, err := buildTopicDSN(s.adminDSN, topic.AppDBRole, plainPass, topic.AppDBName)
		if err != nil {
			return nil, err
		}
		return &TopicDBCredentials{
			DBName: topic.AppDBName,
			Role:   topic.AppDBRole,
			Pass:   plainPass,
			DSN:    dsn,
		}, nil
	}

	shortID := strings.ReplaceAll(topic.ID.String(), "-", "")[:10]
	dbName := "kuroko_app_" + shortID
	roleName := "kuroko_app_" + shortID
	pass := randomHex(20)

	// 1. Ensure main database is not publicly connectable by least-privilege topic roles
	mainDBName := extractDBName(s.adminDSN)
	if mainDBName != "" {
		if _, err := s.pool.Exec(ctx, fmt.Sprintf(`REVOKE CONNECT ON DATABASE %s FROM PUBLIC`, pgx.Identifier{mainDBName}.Sanitize())); err != nil {
			slog.Warn("could not revoke public connect on main db", "db", mainDBName, "err", err)
		}
	}

	// 2. Create least-privilege role if it doesn't exist
	var roleExists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname = $1)`, roleName).Scan(&roleExists); err != nil {
		return nil, fmt.Errorf("check topic role: %w", err)
	}
	if !roleExists {
		// Password is hex-only (safe literal)
		sqlCreateRole := fmt.Sprintf(
			`CREATE ROLE %s WITH LOGIN PASSWORD '%s' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT`,
			pgx.Identifier{roleName}.Sanitize(), pass,
		)
		if _, err := s.pool.Exec(ctx, sqlCreateRole); err != nil {
			return nil, fmt.Errorf("create topic role: %w", err)
		}
	} else {
		sqlAlter := fmt.Sprintf(`ALTER ROLE %s WITH PASSWORD '%s'`, pgx.Identifier{roleName}.Sanitize(), pass)
		if _, err := s.pool.Exec(ctx, sqlAlter); err != nil {
			return nil, fmt.Errorf("rotate topic role password: %w", err)
		}
	}

	// 3. Create dedicated database owned by the topic role
	var dbExists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname = $1)`, dbName).Scan(&dbExists); err != nil {
		return nil, fmt.Errorf("check topic database: %w", err)
	}
	if !dbExists {
		sqlCreateDB := fmt.Sprintf(
			`CREATE DATABASE %s OWNER %s`,
			pgx.Identifier{dbName}.Sanitize(), pgx.Identifier{roleName}.Sanitize(),
		)
		if _, err := s.pool.Exec(ctx, sqlCreateDB); err != nil {
			return nil, fmt.Errorf("create topic database: %w", err)
		}
	}

	// Lock down connect privileges on the new topic DB so sibling topics cannot connect to it
	_, _ = s.pool.Exec(ctx, fmt.Sprintf(`REVOKE ALL ON DATABASE %s FROM PUBLIC`, pgx.Identifier{dbName}.Sanitize()))
	_, _ = s.pool.Exec(ctx, fmt.Sprintf(`GRANT ALL ON DATABASE %s TO %s`, pgx.Identifier{dbName}.Sanitize(), pgx.Identifier{roleName}.Sanitize()))

	// 4. Pre-enable helpful PostgreSQL extensions inside the topic DB as admin
	if err := s.enableTopicExtensions(ctx, dbName, roleName); err != nil {
		slog.Warn("non-fatal error enabling extensions on topic db", "db", dbName, "err", err)
	}

	// 5. Persist credentials on topic record
	if err := s.SaveTopicDBCreds(ctx, topic.ID, dbName, roleName, pass); err != nil {
		return nil, fmt.Errorf("save topic db creds: %w", err)
	}
	topic.AppDBName = dbName
	topic.AppDBRole = roleName
	topic.AppDBPass = pass

	dsn, err := buildTopicDSN(s.adminDSN, roleName, pass, dbName)
	if err != nil {
		return nil, err
	}
	return &TopicDBCredentials{
		DBName: dbName,
		Role:   roleName,
		Pass:   pass,
		DSN:    dsn,
	}, nil
}

func (s *Store) enableTopicExtensions(ctx context.Context, dbName, roleName string) error {
	adminTopicDSN, err := replaceDBName(s.adminDSN, dbName)
	if err != nil {
		return err
	}
	connCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := pgx.Connect(connCtx, adminTopicDSN)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())

	for _, ext := range []string{"pg_trgm", "pgcrypto", "vector"} {
		if _, err := conn.Exec(connCtx, fmt.Sprintf(`CREATE EXTENSION IF NOT EXISTS %s`, pgx.Identifier{ext}.Sanitize())); err != nil {
			slog.Debug("optional extension skipped on topic db", "db", dbName, "ext", ext, "err", err)
		}
	}
	// Ensure topic role owns public schema so it can create tables/schemas freely on PG 15+
	_, _ = conn.Exec(connCtx, fmt.Sprintf(`ALTER SCHEMA public OWNER TO %s`, pgx.Identifier{roleName}.Sanitize()))
	return nil
}

// DropTopicDB cleanly terminates connections and removes the isolated database and role.
func (s *Store) DropTopicDB(ctx context.Context, dbName, roleName string) error {
	if dbName != "" {
		_, _ = s.pool.Exec(ctx, `
			SELECT pg_terminate_backend(pid)
			FROM pg_stat_activity
			WHERE datname = $1 AND pid <> pg_backend_pid()
		`, dbName)
		if _, err := s.pool.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %s`, pgx.Identifier{dbName}.Sanitize())); err != nil {
			return fmt.Errorf("drop topic db %s: %w", dbName, err)
		}
	}
	if roleName != "" {
		if _, err := s.pool.Exec(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS %s`, pgx.Identifier{roleName}.Sanitize())); err != nil {
			return fmt.Errorf("drop topic role %s: %w", roleName, err)
		}
	}
	return nil
}

// InspectTopicDB connects to a topic's isolated PostgreSQL database in READ ONLY mode
// and returns all user-created schemas, tables, columns, and approximate row counts.
func (s *Store) InspectTopicDB(ctx context.Context, dbName string) ([]TableSchema, error) {
	if dbName == "" {
		return nil, nil
	}
	dsn, err := replaceDBName(s.adminDSN, dbName)
	if err != nil {
		return nil, err
	}
	connCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	conn, err := pgx.Connect(connCtx, dsn)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())

	tx, err := conn.BeginTx(connCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(connCtx)

	rows, err := tx.Query(connCtx, `
		SELECT table_schema, table_name, column_name, data_type, is_nullable
		FROM information_schema.columns
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema')
		ORDER BY table_schema, table_name, ordinal_position
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tableMap := map[string]*TableSchema{}
	var order []string
	for rows.Next() {
		var schema, table, col, dtype, nullable string
		if err := rows.Scan(&schema, &table, &col, &dtype, &nullable); err != nil {
			return nil, err
		}
		key := schema + "." + table
		ts, ok := tableMap[key]
		if !ok {
			ts = &TableSchema{Schema: schema, Table: table}
			tableMap[key] = ts
			order = append(order, key)
		}
		ts.Columns = append(ts.Columns, ColumnSchema{
			Name:     col,
			DataType: dtype,
			Nullable: nullable == "YES",
		})
	}

	out := make([]TableSchema, 0, len(order))
	for _, key := range order {
		ts := tableMap[key]
		var cnt int64
		_ = tx.QueryRow(connCtx, fmt.Sprintf(
			`SELECT COUNT(*) FROM %s.%s`,
			pgx.Identifier{ts.Schema}.Sanitize(),
			pgx.Identifier{ts.Table}.Sanitize(),
		)).Scan(&cnt)
		ts.RowCount = cnt
		out = append(out, *ts)
	}
	return out, nil
}

// QueryTopicDBReadOnly runs a safe READ ONLY SQL query on a topic's database (capped at 100 rows, 5s timeout)
// so the Chat Agent can read live data from the topic's Web App.
func (s *Store) QueryTopicDBReadOnly(ctx context.Context, dbName, sqlQuery string) ([]map[string]any, error) {
	if dbName == "" {
		return nil, fmt.Errorf("topic has no provisioned database")
	}
	dsn, err := replaceDBName(s.adminDSN, dbName)
	if err != nil {
		return nil, err
	}
	connCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	conn, err := pgx.Connect(connCtx, dsn)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())

	tx, err := conn.BeginTx(connCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(connCtx)

	rows, err := tx.Query(connCtx, sqlQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	var results []map[string]any
	for rows.Next() {
		if len(results) >= 100 {
			break
		}
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		row := make(map[string]any, len(fields))
		for i, fd := range fields {
			row[string(fd.Name)] = vals[i]
		}
		results = append(results, row)
	}
	if results == nil {
		results = []map[string]any{}
	}
	return results, rows.Err()
}

// NotifyTopicDB sends a PostgreSQL NOTIFY event on the topic's isolated database,
// enabling zero-refresh real-time UI updates via Datastar SSE when the Chat Agent updates topic data.
func (s *Store) NotifyTopicDB(ctx context.Context, dbName, channel, payload string) error {
	if dbName == "" {
		return nil
	}
	dsn, err := replaceDBName(s.adminDSN, dbName)
	if err != nil {
		return err
	}
	connCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := pgx.Connect(connCtx, dsn)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	_, err = conn.Exec(connCtx, `SELECT pg_notify($1, $2)`, channel, payload)
	return err
}

// AdminDSNForTopic returns an admin DSN pointing at a topic's database (used for pg_dump snapshots).
func (s *Store) AdminDSNForTopic(dbName string) (string, error) {
	return replaceDBName(s.adminDSN, dbName)
}

func buildTopicDSN(adminDSN, user, pass, dbName string) (string, error) {
	u, err := url.Parse(adminDSN)
	if err != nil {
		return "", err
	}
	u.User = url.UserPassword(user, pass)
	u.Path = "/" + dbName
	return u.String(), nil
}

func replaceDBName(adminDSN, dbName string) (string, error) {
	u, err := url.Parse(adminDSN)
	if err != nil {
		return "", err
	}
	u.Path = "/" + dbName
	return u.String(), nil
}

func extractDBName(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Path, "/")
}
