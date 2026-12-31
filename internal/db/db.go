package db

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/001_init.sql
var initSQL string

const settingsTableSQL = `
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value_json TEXT NOT NULL,
  updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at DATETIME NOT NULL,
  expires_at DATETIME NOT NULL
);
`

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
	if _, err := conn.Exec(settingsTableSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("apply settings migration: %w", err)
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

// SetSetting persists a JSON-encoded configuration object under key.
func (d *DB) SetSetting(key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = d.SQL.Exec(
		`INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		key, string(raw), time.Now().UTC(),
	)
	return err
}

// GetSetting loads a previously persisted JSON setting into out; returns (false, nil) if absent.
func (d *DB) GetSetting(key string, out any) (bool, error) {
	var raw string
	err := d.SQL.QueryRow(`SELECT value_json FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		return false, err
	}
	return true, nil
}

// DeleteSetting removes a setting key cleanly.
func (d *DB) DeleteSetting(key string) error {
	_, err := d.SQL.Exec(`DELETE FROM settings WHERE key = ?`, key)
	return err
}
