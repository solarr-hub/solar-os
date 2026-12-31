package backup

import (
	"strings"
	"testing"
	"time"
)

func TestBuddyBackupSmartThrottleAndNonDestructiveRestore(t *testing.T) {
	// Smart mode throttles to ~10 Mbps (1250 KB/s) while streaming/gaming
	args, err := BuildEncryptedBackupArgs(BuddySyncSpec{
		PeerName:        "Dad-PowerEdge",
		RepoURL:         "sftp:buddy@100.64.0.5:/mnt/solar/backups/buddy-vault/nick",
		SourcePath:      "/mnt/solar/photos",
		BandwidthMode:   BandwidthSmart,
		ActiveStreaming: true,
	})
	if err != nil {
		t.Fatalf("BuildEncryptedBackupArgs failed: %v", err)
	}
	if !strings.Contains(strings.Join(args, " "), "--limit-upload=1250") {
		t.Fatalf("expected smart throttle flag during active streaming: %v", args)
	}

	// Restore MUST create a new timestamped folder and never overwrite live /mnt/solar/photos
	target, err := BuildNonDestructiveRestoreTarget("/mnt/solar", "photos", time.Date(2026, 12, 31, 9, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("BuildNonDestructiveRestoreTarget failed: %v", err)
	}
	if target != "/mnt/solar/photos (Restored 2026-12-31_0930)" {
		t.Fatalf("unexpected non-destructive restore target: %s", target)
	}

	quotaArgs, err := BuildPeerQuotaArgs("tank", "dad-box", 2000)
	if err != nil || quotaArgs[1] != "quota=2000G" {
		t.Fatalf("unexpected ZFS quota args: %v (%v)", quotaArgs, err)
	}
}
