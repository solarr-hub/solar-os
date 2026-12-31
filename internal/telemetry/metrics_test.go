package telemetry

import "testing"

func TestCollectorCapturesLiveSnapshot(t *testing.T) {
	c := NewCollector(10)
	snap := c.Snapshot()
	if snap.CPUCores <= 0 {
		t.Fatalf("expected positive CPU cores, got %d", snap.CPUCores)
	}
	if len(snap.History) == 0 {
		t.Fatalf("expected at least 1 telemetry sample")
	}
}
