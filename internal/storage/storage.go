package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// DiskCandidate represents a physical disk inspected for SolarOS storage pool creation.
type DiskCandidate struct {
	Device           string `json:"device"`
	ByID             string `json:"by_id,omitempty"`
	Model            string `json:"model"`
	Serial           string `json:"serial,omitempty"`
	SizeBytes        uint64 `json:"size_bytes"`
	SectorSize       int    `json:"sector_size"`
	Transport        string `json:"transport"`
	IsSSD            bool   `json:"is_ssd"`
	IsBoot           bool   `json:"is_boot"`
	HasPartitions    bool   `json:"has_partitions"`
	Needs512Reformat bool   `json:"needs_512_reformat"` // Dell PowerEdge enterprise SAS 520-byte / T10-PI DIF
	IsSMR            bool   `json:"is_smr"`
	SmartHealthy     bool   `json:"smart_healthy"`
	TemperatureC     int    `json:"temperature_c,omitempty"`
	WearPercent      int    `json:"wear_percent,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
}

// PoolRecommendation explains the optimal storage layout in plain English.
type PoolRecommendation struct {
	PoolType          string   `json:"pool_type"` // zfs-single | zfs-mirror | zfs-raidz1 | zfs-raidz2 | flexpool
	Title             string   `json:"title"`
	Summary           string   `json:"summary"`
	UsableBytes       uint64   `json:"usable_bytes"`
	FaultTolerance    int      `json:"fault_tolerance"`
	RecommendedDisks  []string `json:"recommended_disks"`
	Warnings          []string `json:"warnings,omitempty"`
}

// ShareSpec defines a user-friendly Public/Private SMB + NFS + TimeMachine folder share.
type ShareSpec struct {
	Name               string   `json:"name"`
	Path               string   `json:"path"`
	Visibility         string   `json:"visibility"` // public | private
	AllowedUsers       []string `json:"allowed_users,omitempty"`
	ReadOnlyUsers      []string `json:"read_only_users,omitempty"`
	SMBEnabled         bool     `json:"smb_enabled"`
	NFSEnabled         bool     `json:"nfs_enabled"`
	TimeMachineEnabled bool     `json:"timemachine_enabled"`
	AIIndexEnabled     bool     `json:"ai_index_enabled"`
}

// CommandRunner abstracts system storage commands so unit tests never touch real host disks.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// KnownSMRPrefixes flags common consumer SMR HDD model families that severely degrade ZFS RAIDZ rebuilds.
var KnownSMRPrefixes = []string{
	"WD20EFAX", "WD30EFAX", "WD40EFAX", "WD60EFAX", // WD Red SMR
	"ST2000DM008", "ST4000DM004", "ST6000DM003", "ST8000DM004", // Seagate Barracuda SMR
	"HDWD120", "HDWD130", // Toshiba P300 SMR
}

// DetectSMR returns true if the drive model matches a known SMR hard drive family.
func DetectSMR(model string) bool {
	upper := strings.ToUpper(strings.TrimSpace(model))
	for _, prefix := range KnownSMRPrefixes {
		if strings.Contains(upper, prefix) {
			return true
		}
	}
	return false
}

// InspectCandidate enriches a disk with SMR warnings and 520-byte enterprise SAS detection.
func InspectCandidate(d DiskCandidate) DiskCandidate {
	d.Warnings = nil
	if d.SectorSize == 520 || d.SectorSize == 528 {
		d.Needs512Reformat = true
		d.Warnings = append(d.Warnings, fmt.Sprintf("Enterprise SAS %d-byte sector format detected (T10-PI DIF) — click 'Reformat to 512-byte' before pooling.", d.SectorSize))
	}
	if !d.IsSSD && DetectSMR(d.Model) {
		d.IsSMR = true
		d.Warnings = append(d.Warnings, "SMR (Shingled Magnetic Recording) hard drive detected — avoid ZFS RAIDZ; use FlexPool or single-drive pool instead.")
	}
	if d.WearPercent >= 85 {
		d.Warnings = append(d.Warnings, fmt.Sprintf("High SSD wear detected (%d%% used).", d.WearPercent))
	}
	if !d.SmartHealthy {
		d.Warnings = append(d.Warnings, "SMART health check failed — do not store irreplaceable data on this drive.")
	}
	return d
}

// RecommendPool computes the safest, highest-value storage layout for available data drives.
func RecommendPool(candidates []DiskCandidate) (PoolRecommendation, error) {
	usable := make([]DiskCandidate, 0, len(candidates))
	var warnings []string
	for _, raw := range candidates {
		d := InspectCandidate(raw)
		if d.IsBoot || !d.SmartHealthy || d.SizeBytes == 0 {
			continue
		}
		if d.Needs512Reformat {
			warnings = append(warnings, fmt.Sprintf("%s (%s) requires 520->512 byte SAS reformat first.", d.Device, d.Model))
		}
		if d.IsSMR {
			warnings = append(warnings, fmt.Sprintf("%s (%s) is an SMR drive — FlexPool recommended over ZFS RAIDZ.", d.Device, d.Model))
		}
		usable = append(usable, d)
	}
	if len(usable) == 0 {
		return PoolRecommendation{}, errors.New("no healthy unused data drives available")
	}

	sort.Slice(usable, func(i, j int) bool { return usable[i].SizeBytes < usable[j].SizeBytes })
	smallest := usable[0].SizeBytes
	largest := usable[len(usable)-1].SizeBytes
	devNames := make([]string, len(usable))
	var totalSum uint64
	hasSMR := false
	for i, d := range usable {
		devNames[i] = d.Device
		totalSum += d.SizeBytes
		if d.IsSMR {
			hasSMR = true
		}
	}

	// Mismatched sizes (>15% variance) or SMR drives -> Unraid-style FlexPool (MergerFS + SnapRAID)
	sizeVariance := float64(largest-smallest) / float64(largest)
	if len(usable) >= 2 && (sizeVariance > 0.15 || (hasSMR && len(usable) >= 3)) {
		usableBytes := totalSum - largest // largest drive holds SnapRAID parity
		return PoolRecommendation{
			PoolType:         "flexpool",
			Title:            "FlexPool (Mixed-Size Protected Pool)",
			Summary:          fmt.Sprintf("%d drives of mixed sizes detected — FlexPool uses every gigabyte with 1 parity drive (%.1f TB usable).", len(usable), bytesToTB(usableBytes)),
			UsableBytes:      usableBytes,
			FaultTolerance:   1,
			RecommendedDisks: devNames,
			Warnings:         warnings,
		}, nil
	}

	switch {
	case len(usable) == 1:
		return PoolRecommendation{
			PoolType:         "zfs-single",
			Title:            "Single ZFS Pool (Expandable Later)",
			Summary:          fmt.Sprintf("1 drive detected (%.1f TB usable). Add a matching drive anytime to upgrade to Mirror protection.", bytesToTB(smallest)),
			UsableBytes:      smallest,
			FaultTolerance:   0,
			RecommendedDisks: devNames,
			Warnings:         warnings,
		}, nil
	case len(usable) == 2:
		return PoolRecommendation{
			PoolType:         "zfs-mirror",
			Title:            "Protected ZFS Mirror (RAID 1)",
			Summary:          fmt.Sprintf("2 matching drives — survives 1 drive failing with zero data loss (%.1f TB usable).", bytesToTB(smallest)),
			UsableBytes:      smallest,
			FaultTolerance:   1,
			RecommendedDisks: devNames,
			Warnings:         warnings,
		}, nil
	case len(usable) <= 5:
		usableBytes := smallest * uint64(len(usable)-1)
		return PoolRecommendation{
			PoolType:         "zfs-raidz1",
			Title:            "Protected ZFS RAIDZ1",
			Summary:          fmt.Sprintf("%d matching drives — survives 1 drive failing while maximizing space (%.1f TB usable, single-drive expandable).", len(usable), bytesToTB(usableBytes)),
			UsableBytes:      usableBytes,
			FaultTolerance:   1,
			RecommendedDisks: devNames,
			Warnings:         warnings,
		}, nil
	default:
		usableBytes := smallest * uint64(len(usable)-2)
		return PoolRecommendation{
			PoolType:         "zfs-raidz2",
			Title:            "Enterprise ZFS RAIDZ2",
			Summary:          fmt.Sprintf("%d drives — survives 2 simultaneous drive failures (%.1f TB usable). Ideal for large PowerEdge bays.", len(usable), bytesToTB(usableBytes)),
			UsableBytes:      usableBytes,
			FaultTolerance:   2,
			RecommendedDisks: devNames,
			Warnings:         warnings,
		}, nil
	}
}

// BuildZPoolCreateArgs generates safe OpenZFS pool creation args (ashift=12, lz4, atime=off).
func BuildZPoolCreateArgs(poolName, poolType, mountPoint string, devices []string) ([]string, error) {
	if strings.TrimSpace(poolName) == "" || len(devices) == 0 {
		return nil, errors.New("poolName and at least one device are required")
	}
	args := []string{
		"create",
		"-f",
		"-o", "ashift=12",
		"-O", "compression=lz4",
		"-O", "atime=off",
		"-O", "xattr=sa",
		"-O", "acltype=posixacl",
		"-m", mountPoint,
		poolName,
	}
	switch poolType {
	case "zfs-single":
		args = append(args, devices...)
	case "zfs-mirror":
		if len(devices) < 2 {
			return nil, errors.New("zfs-mirror requires at least 2 devices")
		}
		args = append(args, "mirror")
		args = append(args, devices...)
	case "zfs-raidz1":
		if len(devices) < 3 {
			return nil, errors.New("zfs-raidz1 requires at least 3 devices")
		}
		args = append(args, "raidz1")
		args = append(args, devices...)
	case "zfs-raidz2":
		if len(devices) < 4 {
			return nil, errors.New("zfs-raidz2 requires at least 4 devices")
		}
		args = append(args, "raidz2")
		args = append(args, devices...)
	default:
		return nil, fmt.Errorf("unsupported ZFS pool type: %s", poolType)
	}
	return args, nil
}

// BuildSASReformatArgs returns the exact sg_format command to convert 520-byte T10-PI SAS drives to 512-byte.
func BuildSASReformatArgs(device string) []string {
	return []string{"--format", "--size=512", "--fmtpinfo=0", device}
}

// SnapshotDataset creates an atomic <1s ZFS snapshot prior to app/mod updates.
func SnapshotDataset(ctx context.Context, runner CommandRunner, dataset, tag string) (string, error) {
	snap := fmt.Sprintf("%s@%s", dataset, tag)
	if out, err := runner.Run(ctx, "zfs", "snapshot", snap); err != nil {
		return "", fmt.Errorf("zfs snapshot %s: %w (%s)", snap, err, strings.TrimSpace(string(out)))
	}
	return snap, nil
}

// RollbackDataset reverts a ZFS dataset cleanly to a pre-update snapshot.
func RollbackDataset(ctx context.Context, runner CommandRunner, snapshot string) error {
	if out, err := runner.Run(ctx, "zfs", "rollback", "-r", snapshot); err != nil {
		return fmt.Errorf("zfs rollback %s: %w (%s)", snapshot, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// RenderSambaShareBlock renders a clean Windows & macOS Time Machine compatible smb.conf stanza.
func RenderSambaShareBlock(s ShareSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s]\n", s.Name)
	fmt.Fprintf(&b, "   path = %s\n", s.Path)
	b.WriteString("   browseable = yes\n")
	b.WriteString("   read only = no\n")
	b.WriteString("   create mask = 0664\n")
	b.WriteString("   directory mask = 0775\n")
	b.WriteString("   force user = solar\n")
	b.WriteString("   force group = media\n")
	if s.Visibility == "public" {
		b.WriteString("   guest ok = yes\n")
	} else {
		b.WriteString("   guest ok = no\n")
		if len(s.AllowedUsers) > 0 {
			fmt.Fprintf(&b, "   valid users = %s\n", strings.Join(s.AllowedUsers, " "))
		}
		if len(s.ReadOnlyUsers) > 0 {
			fmt.Fprintf(&b, "   read list = %s\n", strings.Join(s.ReadOnlyUsers, " "))
		}
	}
	if s.TimeMachineEnabled {
		b.WriteString("   vfs objects = fruit streams_xattr\n")
		b.WriteString("   fruit:time machine = yes\n")
		b.WriteString("   fruit:aapl = yes\n")
	}
	return b.String()
}

// ParseSmartctlJSON parses `smartctl -j -a <dev>` output into health, temp, wear, and sector size.
func ParseSmartctlJSON(raw []byte) (healthy bool, tempC int, wearPct int, sectorSize int, err error) {
	var parsed struct {
		SmartStatus struct {
			Passed bool `json:"passed"`
		} `json:"smart_status"`
		Temperature struct {
			Current int `json:"current"`
		} `json:"temperature"`
		NVMeLog struct {
			PercentageUsed int `json:"percentage_used"`
		} `json:"nvme_smart_health_information_log"`
		LogicalBlockSize int `json:"logical_block_size"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return false, 0, 0, 0, err
	}
	return parsed.SmartStatus.Passed, parsed.Temperature.Current, parsed.NVMeLog.PercentageUsed, parsed.LogicalBlockSize, nil
}

func bytesToTB(b uint64) float64 {
	return float64(b) / 1e12
}
