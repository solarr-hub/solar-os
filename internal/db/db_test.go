package db

import (
	"path/filepath"
	"testing"
)

func TestOpenMigrateAuditAndSettings(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "solar.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer store.Close()

	if err := store.RecordAudit("admin", "create_pool", "tank", `{"type":"zfs-raidz1"}`); err != nil {
		t.Fatalf("RecordAudit failed: %v", err)
	}

	type sampleCfg struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	if err := store.SetSetting("truenas", sampleCfg{Host: "192.168.1.50", Port: 443}); err != nil {
		t.Fatalf("SetSetting failed: %v", err)
	}

	var got sampleCfg
	ok, err := store.GetSetting("truenas", &got)
	if err != nil || !ok || got.Host != "192.168.1.50" {
		t.Fatalf("GetSetting failed: ok=%v err=%v got=%+v", ok, err, got)
	}

	if err := store.DeleteSetting("truenas"); err != nil {
		t.Fatalf("DeleteSetting failed: %v", err)
	}
	ok, err = store.GetSetting("truenas", &got)
	if err != nil || ok {
		t.Fatalf("expected deleted setting to be absent: ok=%v err=%v", ok, err)
	}
}
