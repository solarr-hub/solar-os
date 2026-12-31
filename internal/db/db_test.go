package db

import (
	"path/filepath"
	"testing"
)

func TestOpenMigrateAndAudit(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "solar.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer store.Close()

	if err := store.RecordAudit("admin", "create_pool", "tank", `{"type":"zfs-raidz1"}`); err != nil {
		t.Fatalf("RecordAudit failed: %v", err)
	}

	var count int
	if err := store.SQL.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE target = 'tank'`).Scan(&count); err != nil {
		t.Fatalf("query audit_log failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 audit row, got %d", count)
	}
}
