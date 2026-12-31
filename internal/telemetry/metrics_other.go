//go:build !linux && !windows

package telemetry

func collectOSSample() Sample {
	return Sample{}
}

func readHostUptimeSeconds() uint64 {
	return 0
}
