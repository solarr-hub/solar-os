package health

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

//go:embed advisories.json
var advisoriesJSON []byte

type Severity string

const (
	StatusPass Severity = "pass"
	StatusWarn Severity = "warn"
	StatusFail Severity = "fail"
)

type Advisory struct {
	ID             string   `json:"id"`
	MatchSubstring string   `json:"match_substring"`
	Severity       Severity `json:"severity"`
	Title          string   `json:"title"`
	Recommendation string   `json:"recommendation"`
}

type CheckResult struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Status  Severity `json:"status"`
	Summary string   `json:"summary"`
	Action  string   `json:"action,omitempty"`
}

type DiagnosticReport struct {
	NodeID        string        `json:"node_id"`
	Timestamp     time.Time     `json:"timestamp"`
	OverallStatus Severity      `json:"overall_status"`
	PassCount     int           `json:"pass_count"`
	WarnCount     int           `json:"warn_count"`
	FailCount     int           `json:"fail_count"`
	Checks        []CheckResult `json:"checks"`
}

// NodeTelemetrySnapshot holds the raw readings evaluated by the 20-point SolarOS diagnostic suite.
type NodeTelemetrySnapshot struct {
	NodeID              string
	ZFSHealth           string // ONLINE | RESILVERING | DEGRADED | FAULTED | NONE
	ZFSCapacityPct      int
	BootFreePct         int
	SmartAllPassed      bool
	SmartBadSectors     int
	MaxNVMeWearPct      int
	MaxHDDTempC         int
	MaxNVMeTempC        int
	MaxCPUTempC         int
	MaxGPUTempC         int
	StalledFans         int
	ECCCorrectable      int
	ECCUncorrectable    int
	OOMKillsLast7Days   int
	UPSPresent          bool
	UPSOnBattery        bool
	UPSChargePct        int
	NICPacketErrors     int
	SplitDNSHealthy     bool
	NTPSynced           bool
	DockerHealthy       bool
	IncusHealthy        bool
	VPNKillSwitchOK     bool
	HardwareIdentifiers []string // dmidecode + lspci strings
}

// LoadAdvisories parses the embedded open-source hardware advisory database.
func LoadAdvisories() ([]Advisory, error) {
	var list []Advisory
	if err := json.Unmarshal(advisoriesJSON, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// MatchAdvisories checks hardware identifiers against known Linux/NAS quirks.
func MatchAdvisories(hwStrings []string) []Advisory {
	list, err := LoadAdvisories()
	if err != nil {
		return nil
	}
	joined := strings.ToLower(strings.Join(hwStrings, "\n"))
	var matched []Advisory
	for _, adv := range list {
		if strings.Contains(joined, strings.ToLower(adv.MatchSubstring)) {
			matched = append(matched, adv)
		}
	}
	return matched
}

// EvaluateDiagnostics runs all 20 SolarOS hardware & system health checks and produces a structured report.
func EvaluateDiagnostics(s NodeTelemetrySnapshot) DiagnosticReport {
	checks := make([]CheckResult, 0, 20)
	add := func(id, name string, st Severity, summary, action string) {
		checks = append(checks, CheckResult{ID: id, Name: name, Status: st, Summary: summary, Action: action})
	}

	// 1. ZFS Pool Health
	switch strings.ToUpper(s.ZFSHealth) {
	case "", "NONE", "ONLINE":
		add("zfs-health", "ZFS Pool Health", StatusPass, "All storage pools healthy (ONLINE)", "")
	case "RESILVERING":
		add("zfs-health", "ZFS Pool Health", StatusWarn, "ZFS pool currently resilvering", "Wait for resilver to complete before rebooting")
	default:
		add("zfs-health", "ZFS Pool Health", StatusFail, "ZFS pool degraded or faulted: "+s.ZFSHealth, "Inspect failing drive and run Drive Replacement wizard")
	}

	// 2. ZFS Pool Capacity
	switch {
	case s.ZFSCapacityPct >= 90:
		add("zfs-capacity", "Storage Pool Capacity", StatusFail, fmt.Sprintf("Pool is %d%% full (severe ZFS slowdown risk)", s.ZFSCapacityPct), "Expand pool or clean old media")
	case s.ZFSCapacityPct >= 80:
		add("zfs-capacity", "Storage Pool Capacity", StatusWarn, fmt.Sprintf("Pool is %d%% full", s.ZFSCapacityPct), "Consider adding a drive via RAIDZ Expansion")
	default:
		add("zfs-capacity", "Storage Pool Capacity", StatusPass, fmt.Sprintf("Pool usage healthy (%d%%)", s.ZFSCapacityPct), "")
	}

	// 3. Boot Drive Free Space
	switch {
	case s.BootFreePct < 5:
		add("boot-space", "Boot SSD Free Space", StatusFail, fmt.Sprintf("Critically low boot space (%d%% free)", s.BootFreePct), "Prune unused Docker images immediately")
	case s.BootFreePct < 15:
		add("boot-space", "Boot SSD Free Space", StatusWarn, fmt.Sprintf("Low boot space (%d%% free)", s.BootFreePct), "Run Docker image cleanup")
	default:
		add("boot-space", "Boot SSD Free Space", StatusPass, fmt.Sprintf("Boot drive has %d%% free space", s.BootFreePct), "")
	}

	// 4. SMART Overall Health
	if s.SmartAllPassed {
		add("smart-overall", "SMART Overall Health", StatusPass, "Every drive passed SMART self-assessment", "")
	} else {
		add("smart-overall", "SMART Overall Health", StatusFail, "One or more drives failed SMART health", "Back up immediately and replace flagged drive")
	}

	// 5. SMART Bad / Pending Sectors
	if s.SmartBadSectors == 0 {
		add("smart-sectors", "Drive Sector Integrity", StatusPass, "Zero reallocated or pending bad sectors", "")
	} else {
		add("smart-sectors", "Drive Sector Integrity", StatusWarn, fmt.Sprintf("%d reallocated/pending sectors detected", s.SmartBadSectors), "Run Deep Check and monitor sector growth")
	}

	// 6. NVMe Wear Level
	switch {
	case s.MaxNVMeWearPct >= 95:
		add("nvme-wear", "NVMe SSD Endurance", StatusFail, fmt.Sprintf("NVMe wear critical (%d%% used)", s.MaxNVMeWearPct), "Replace worn NVMe SSD soon")
	case s.MaxNVMeWearPct >= 80:
		add("nvme-wear", "NVMe SSD Endurance", StatusWarn, fmt.Sprintf("NVMe wear elevated (%d%% used)", s.MaxNVMeWearPct), "Plan replacement SSD")
	default:
		add("nvme-wear", "NVMe SSD Endurance", StatusPass, fmt.Sprintf("NVMe wear healthy (%d%% max)", s.MaxNVMeWearPct), "")
	}

	// 7. Drive Temperatures
	switch {
	case s.MaxHDDTempC > 55 || s.MaxNVMeTempC > 80:
		add("drive-temp", "Drive Temperatures", StatusFail, fmt.Sprintf("Overheating drive (HDD %d°C / NVMe %d°C)", s.MaxHDDTempC, s.MaxNVMeTempC), "Check chassis airflow and fan curve")
	case s.MaxHDDTempC > 48 || s.MaxNVMeTempC > 70:
		add("drive-temp", "Drive Temperatures", StatusWarn, fmt.Sprintf("Warm drives (HDD %d°C / NVMe %d°C)", s.MaxHDDTempC, s.MaxNVMeTempC), "Increase chassis intake fan speed")
	default:
		add("drive-temp", "Drive Temperatures", StatusPass, fmt.Sprintf("Drive temps normal (HDD %d°C / NVMe %d°C)", s.MaxHDDTempC, s.MaxNVMeTempC), "")
	}

	// 8. CPU Temperature
	switch {
	case s.MaxCPUTempC >= 92:
		add("cpu-temp", "CPU & VRM Thermals", StatusFail, fmt.Sprintf("CPU overheating (%d°C)", s.MaxCPUTempC), "Check heatsink/paste/fans")
	case s.MaxCPUTempC >= 80:
		add("cpu-temp", "CPU & VRM Thermals", StatusWarn, fmt.Sprintf("CPU running warm (%d°C)", s.MaxCPUTempC), "Inspect airflow under load")
	default:
		add("cpu-temp", "CPU & VRM Thermals", StatusPass, fmt.Sprintf("CPU temperature healthy (%d°C)", s.MaxCPUTempC), "")
	}

	// 9. Chassis Fans (lm-sensors / IPMI)
	if s.StalledFans > 0 {
		add("fans", "Chassis & Server Fans", StatusFail, fmt.Sprintf("%d stalled fan(s) detected (0 RPM)", s.StalledFans), "Replace failed fan module")
	} else {
		add("fans", "Chassis & Server Fans", StatusPass, "All monitored fans spinning normally", "")
	}

	// 10. ECC Memory Stability (EDAC)
	switch {
	case s.ECCUncorrectable > 0:
		add("ecc-ram", "ECC Memory Stability", StatusFail, fmt.Sprintf("%d uncorrectable ECC RAM error(s)!", s.ECCUncorrectable), "Identify and replace failing DIMM immediately")
	case s.ECCCorrectable > 0:
		add("ecc-ram", "ECC Memory Stability", StatusWarn, fmt.Sprintf("%d correctable ECC RAM error(s)", s.ECCCorrectable), "Monitor DIMM error counter via IPMI")
	default:
		add("ecc-ram", "ECC Memory Stability", StatusPass, "Zero ECC memory errors", "")
	}

	// 11. OOM Killer History
	if s.OOMKillsLast7Days > 0 {
		add("oom-kills", "Memory Pressure (OOM)", StatusWarn, fmt.Sprintf("%d out-of-memory kill(s) in past 7 days", s.OOMKillsLast7Days), "Lower game server or VM RAM allocation")
	} else {
		add("oom-kills", "Memory Pressure (OOM)", StatusPass, "Zero OOM kills in past 7 days", "")
	}

	// 12. GPU Thermals
	switch {
	case s.MaxGPUTempC >= 92:
		add("gpu-temp", "GPU Health & Thermals", StatusFail, fmt.Sprintf("GPU overheating (%d°C)", s.MaxGPUTempC), "Check GPU fans and AI/transcode load")
	case s.MaxGPUTempC >= 82:
		add("gpu-temp", "GPU Health & Thermals", StatusWarn, fmt.Sprintf("GPU running warm (%d°C)", s.MaxGPUTempC), "Check case airflow")
	default:
		add("gpu-temp", "GPU Health & Thermals", StatusPass, fmt.Sprintf("GPU thermals healthy (%d°C)", s.MaxGPUTempC), "")
	}

	// 13. UPS Battery Backup
	switch {
	case !s.UPSPresent:
		add("ups", "UPS Battery Backup", StatusWarn, "No UPS detected via NUT/PeaNUT", "Connect a USB UPS for graceful power-outage shutdowns")
	case s.UPSOnBattery && s.UPSChargePct < 20:
		add("ups", "UPS Battery Backup", StatusFail, fmt.Sprintf("UPS critical on battery (%d%%) — shutdown imminent", s.UPSChargePct), "Initiating safe ZFS sync & poweroff")
	case s.UPSOnBattery:
		add("ups", "UPS Battery Backup", StatusWarn, fmt.Sprintf("Running on UPS battery (%d%%)", s.UPSChargePct), "Check wall power")
	default:
		add("ups", "UPS Battery Backup", StatusPass, fmt.Sprintf("UPS online (%d%% charge)", s.UPSChargePct), "")
	}

	// 14. Network Errors
	if s.NICPacketErrors > 100 {
		add("nic-errors", "Network Interface Health", StatusWarn, fmt.Sprintf("%d NIC RX/TX errors detected", s.NICPacketErrors), "Inspect Ethernet cable or switch port")
	} else {
		add("nic-errors", "Network Interface Health", StatusPass, "Network interfaces clean", "")
	}

	// 15. Split-DNS & Rebind Check
	if s.SplitDNSHealthy {
		add("dns-split", "Local Split-DNS & Rebind", StatusPass, "Local domain resolution healthy", "")
	} else {
		add("dns-split", "Local Split-DNS & Rebind", StatusWarn, "Local Split-DNS mismatch detected", "Verify AdGuard Home DNS rewrite or router DNS rebind rules")
	}

	// 16. System Clock / NTP
	if s.NTPSynced {
		add("ntp-clock", "System Clock & NTP", StatusPass, "System clock synchronized", "")
	} else {
		add("ntp-clock", "System Clock & NTP", StatusWarn, "System clock not NTP-synced (breaks SSL/WireGuard)", "Enable systemd-timesyncd")
	}

	// 17. Docker Engine
	if s.DockerHealthy {
		add("docker", "Docker Container Engine", StatusPass, "Docker Engine healthy", "")
	} else {
		add("docker", "Docker Container Engine", StatusFail, "Docker Engine unreachable", "Restart docker.service")
	}

	// 18. Incus Hypervisor
	if s.IncusHealthy {
		add("incus", "Incus VM Hypervisor", StatusPass, "Incus hypervisor healthy", "")
	} else {
		add("incus", "Incus VM Hypervisor", StatusWarn, "Incus daemon not active on this node", "Install/enable incus.service to deploy VMs")
	}

	// 19. VPN Kill-Switch Audit
	if s.VPNKillSwitchOK {
		add("vpn-audit", "VPN Kill-Switch Audit", StatusPass, "Gluetun tunnel verified & isolated", "")
	} else {
		add("vpn-audit", "VPN Kill-Switch Audit", StatusWarn, "VPN tunnel not verified yet", "Upload WireGuard wg0.conf in VPN Wizard")
	}

	// 20. Known Hardware Advisories
	matched := MatchAdvisories(s.HardwareIdentifiers)
	if len(matched) == 0 {
		add("hw-advisories", "Hardware Advisories", StatusPass, "No known hardware compatibility advisories", "")
	} else {
		titles := make([]string, len(matched))
		for i, m := range matched {
			titles[i] = m.Title
		}
		add("hw-advisories", "Hardware Advisories", StatusWarn, strings.Join(titles, "; "), matched[0].Recommendation)
	}

	rep := DiagnosticReport{
		NodeID:        s.NodeID,
		Timestamp:     time.Now().UTC(),
		OverallStatus: StatusPass,
		Checks:        checks,
	}
	for _, c := range checks {
		switch c.Status {
		case StatusPass:
			rep.PassCount++
		case StatusWarn:
			rep.WarnCount++
			if rep.OverallStatus == StatusPass {
				rep.OverallStatus = StatusWarn
			}
		case StatusFail:
			rep.FailCount++
			rep.OverallStatus = StatusFail
		}
	}
	return rep
}
