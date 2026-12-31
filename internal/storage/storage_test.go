package storage

import (
	"context"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls [][]string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	return []byte("ok"), nil
}

func TestRecommendPoolLayouts(t *testing.T) {
	const tb4 = uint64(4_000_000_000_000)
	const tb8 = uint64(8_000_000_000_000)

	// 3 matching 4 TB drives -> ZFS RAIDZ1 (8 TB usable, survives 1 failure)
	rec, err := RecommendPool([]DiskCandidate{
		{Device: "/dev/sda", Model: "Boot NVMe", SizeBytes: 256_000_000_000, IsBoot: true, SmartHealthy: true},
		{Device: "/dev/sdb", Model: "Seagate Exos", SizeBytes: tb4, SmartHealthy: true, SectorSize: 512},
		{Device: "/dev/sdc", Model: "Seagate Exos", SizeBytes: tb4, SmartHealthy: true, SectorSize: 512},
		{Device: "/dev/sdd", Model: "Seagate Exos", SizeBytes: tb4, SmartHealthy: true, SectorSize: 512},
	})
	if err != nil {
		t.Fatalf("RecommendPool failed: %v", err)
	}
	if rec.PoolType != "zfs-raidz1" || rec.UsableBytes != 2*tb4 || rec.FaultTolerance != 1 {
		t.Fatalf("unexpected RAIDZ1 recommendation: %+v", rec)
	}

	// Mismatched 4 TB + 8 TB drives -> FlexPool (MergerFS + SnapRAID)
	mixed, err := RecommendPool([]DiskCandidate{
		{Device: "/dev/sdb", Model: "WD Red Plus", SizeBytes: tb4, SmartHealthy: true, SectorSize: 512},
		{Device: "/dev/sdc", Model: "WD Red Plus", SizeBytes: tb8, SmartHealthy: true, SectorSize: 512},
	})
	if err != nil {
		t.Fatalf("mixed RecommendPool failed: %v", err)
	}
	if mixed.PoolType != "flexpool" || mixed.UsableBytes != tb4 {
		t.Fatalf("expected flexpool with 4 TB usable, got %+v", mixed)
	}
}

func TestSAS520ByteAndSMRDetection(t *testing.T) {
	sas := InspectCandidate(DiskCandidate{
		Device: "/dev/sde", Model: "HGST HUS726060AL5210", SizeBytes: 6_000_000_000_000,
		SectorSize: 520, SmartHealthy: true,
	})
	if !sas.Needs512Reformat || len(sas.Warnings) == 0 {
		t.Fatalf("expected 520-byte SAS drive to trigger Needs512Reformat warning: %+v", sas)
	}

	smr := InspectCandidate(DiskCandidate{
		Device: "/dev/sdf", Model: "WD40EFAX-68JH4N0", SizeBytes: 4_000_000_000_000,
		SectorSize: 512, SmartHealthy: true,
	})
	if !smr.IsSMR {
		t.Fatalf("expected WD40EFAX to be flagged as SMR")
	}
}

func TestZFSSnapshotRollbackAndSambaRender(t *testing.T) {
	r := &fakeRunner{}
	snap, err := SnapshotDataset(context.Background(), r, "tank/appdata/jellyfin", "pre-update-1")
	if err != nil || snap != "tank/appdata/jellyfin@pre-update-1" {
		t.Fatalf("SnapshotDataset failed: %v (%s)", err, snap)
	}
	if err := RollbackDataset(context.Background(), r, snap); err != nil {
		t.Fatalf("RollbackDataset failed: %v", err)
	}
	if len(r.calls) != 2 || r.calls[0][0] != "zfs" || r.calls[1][1] != "rollback" {
		t.Fatalf("unexpected zfs commands: %+v", r.calls)
	}

	smb := RenderSambaShareBlock(ShareSpec{
		Name: "backups", Path: "/mnt/solar/backups", Visibility: "private",
		AllowedUsers: []string{"solarr"}, TimeMachineEnabled: true,
	})
	if !strings.Contains(smb, "fruit:time machine = yes") || !strings.Contains(smb, "valid users = solarr") {
		t.Fatalf("unexpected smb stanza:\n%s", smb)
	}
}
