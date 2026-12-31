package health

import "testing"

func TestEvaluateDiagnostics20ChecksAndAdvisories(t *testing.T) {
	rep := EvaluateDiagnostics(NodeTelemetrySnapshot{
		NodeID:              "hub-local",
		ZFSHealth:           "ONLINE",
		ZFSCapacityPct:      45,
		BootFreePct:         62,
		SmartAllPassed:      true,
		MaxHDDTempC:         36,
		MaxNVMeTempC:        42,
		MaxCPUTempC:         51,
		MaxGPUTempC:         48,
		UPSPresent:          true,
		UPSChargePct:        100,
		SplitDNSHealthy:     true,
		NTPSynced:           true,
		DockerHealthy:       true,
		IncusHealthy:        true,
		VPNKillSwitchOK:     true,
		HardwareIdentifiers: []string{"Dell PowerEdge R730", "Broadcom MegaRAID SAS-3 3108 PERC H730"},
	})

	if len(rep.Checks) != 20 {
		t.Fatalf("expected exactly 20 diagnostic checks, got %d", len(rep.Checks))
	}
	if rep.OverallStatus != StatusWarn || rep.WarnCount != 1 || rep.FailCount != 0 {
		t.Fatalf("expected 1 warning (PERC H730 advisory) and 0 fails, got %+v", rep)
	}

	// Uncorrectable ECC error must immediately escalate report to FAIL.
	bad := EvaluateDiagnostics(NodeTelemetrySnapshot{
		NodeID:           "hub-local",
		ZFSHealth:        "ONLINE",
		BootFreePct:      50,
		SmartAllPassed:   true,
		ECCUncorrectable: 2,
		DockerHealthy:    true,
	})
	if bad.OverallStatus != StatusFail || bad.FailCount == 0 {
		t.Fatalf("expected FAIL status on uncorrectable ECC error, got %+v", bad)
	}
}
