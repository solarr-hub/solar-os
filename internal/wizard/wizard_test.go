package wizard

import (
	"testing"
)

func TestWizardTrackerLifecycle(t *testing.T) {
	tr := NewTracker()
	if tr.Snapshot() != nil {
		t.Fatalf("expected nil initial snapshot")
	}

	bundles := BuiltinBundles()
	if len(bundles) < 4 {
		t.Fatalf("expected at least 4 guided bundles, got %d", len(bundles))
	}

	id := tr.Start([]Step{
		{ID: "storage", Title: "Set up storage", Status: StepPending},
		{ID: "vpn", Title: "Arm VPN kill-switch", Status: StepPending},
	})
	if id == "" {
		t.Fatal("expected non-empty run id")
	}

	tr.SetStep("storage", StepRunning, "Creating pool tank")
	tr.SetStep("storage", StepDone, "Pool tank ready")
	tr.SetStep("vpn", StepSkipped, "No VPN selected yet")
	tr.Finish()

	snap := tr.Snapshot()
	if snap == nil || snap.Running || !snap.Complete || snap.HasError {
		t.Fatalf("unexpected final snapshot: %+v", snap)
	}
	if snap.Steps[0].Status != StepDone || snap.Steps[1].Status != StepSkipped {
		t.Fatalf("unexpected step statuses: %+v", snap.Steps)
	}
	if !HasBundle([]string{"media", "photos"}, "MEDIA") {
		t.Fatal("HasBundle should be case-insensitive")
	}
}
