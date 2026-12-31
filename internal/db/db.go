package db

import (
	"database/sql"
	_ "embed"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/001_init.sql
var initSQL string

// DB wraps the pure-Go SQLite connection pool for solar-hub.
type DB struct {
	SQL *sql.DB
}

// Open initializes SQLite in WAL mode with foreign keys enabled and applies core migrations.
func Open(path string) (*DB, error) {
	dsn := path
	if path != ":memory:" {
		dsn = fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)", path)
	}
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	if _, err := conn.Exec("PRAGMA foreign_keys = ON;"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := conn.Exec(initSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("apply 001_init.sql: %w", err)
	}
	return &DB{SQL: conn}, nil
}

func (d *DB) Close() error {
	if d == nil || d.SQL == nil {
		return nil
	}
	return d.SQL.Close()
}

// RecordAudit writes an immutable administrative action entry to audit_log.
func (d *DB) RecordAudit(actor, action, target, detailsJSON string) error {
	_, err := d.SQL.Exec(
		`INSERT INTO audit_log (actor, action, target, details_json, created_at) VALUES (?, ?, ?, ?, ?)`,
		actor, action, target, detailsJSON, time.Now().UTC(),
	)
	return err
}
