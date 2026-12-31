package backup

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

type BandwidthMode string

const (
	BandwidthFull   BandwidthMode = "full"
	BandwidthSmart  BandwidthMode = "smart"
	BandwidthCustom BandwidthMode = "custom"
)

type BuddySyncSpec struct {
	PeerName        string
	RepoURL         string // e.g. sftp:solar-buddy@100.64.0.9:/mnt/solar/backups/buddy-vault/me
	SourcePath      string
	BandwidthMode   BandwidthMode
	CustomMbps      int
	ActiveStreaming bool // true when Jellyfin/Wolf/Game Server is active -> Smart mode throttles
}

// ComputeUploadLimitKBps calculates safe upload throttling so Buddy Backups never lag gaming or streaming.
func ComputeUploadLimitKBps(mode BandwidthMode, customMbps int, activeStreaming bool) int {
	switch mode {
	case BandwidthFull:
		return 0 // unlimited
	case BandwidthCustom:
		if customMbps <= 0 {
			return 0
		}
		return customMbps * 125 // Mbps -> KB/s
	case BandwidthSmart:
		if activeStreaming {
			return 1250 // throttle gently to ~10 Mbps during active streams/games
		}
		return 0 // full speed overnight / idle
	default:
		return 0
	}
}

// BuildEncryptedBackupArgs builds client-side AES-256 encrypted Restic backup arguments.
// Encryption password is always passed via RESTIC_PASSWORD env var (never CLI args).
func BuildEncryptedBackupArgs(spec BuddySyncSpec) ([]string, error) {
	if strings.TrimSpace(spec.RepoURL) == "" || strings.TrimSpace(spec.SourcePath) == "" {
		return nil, errors.New("repoURL and sourcePath are required")
	}
	args := []string{"-r", spec.RepoURL, "backup", spec.SourcePath, "--one-file-system"}
	if limit := ComputeUploadLimitKBps(spec.BandwidthMode, spec.CustomMbps, spec.ActiveStreaming); limit > 0 {
		args = append(args, fmt.Sprintf("--limit-upload=%d", limit))
	}
	return args, nil
}

// BuildNonDestructiveRestoreTarget enforces SolarOS Security Invariant #2:
// Restoring a folder ALWAYS creates a brand-new timestamped directory and NEVER overwrites live data.
func BuildNonDestructiveRestoreTarget(parentDir, folderName string, at time.Time) (string, error) {
	cleanName := strings.TrimSpace(filepath.Base(folderName))
	if cleanName == "" || cleanName == "." || cleanName == "/" {
		return "", errors.New("invalid folder name for restore")
	}
	stamped := fmt.Sprintf("%s (Restored %s)", cleanName, at.UTC().Format("2006-01-02_1504"))
	return filepath.ToSlash(filepath.Join(parentDir, stamped)), nil
}

// BuildPeerQuotaArgs generates the ZFS command enforcing a buddy's strict storage cap on your pool.
func BuildPeerQuotaArgs(poolName, peerID string, quotaGB int) ([]string, error) {
	if quotaGB <= 0 {
		return nil, errors.New("quotaGB must be positive")
	}
	dataset := fmt.Sprintf("%s/backups/buddy-vault/%s", poolName, peerID)
	return []string{"set", fmt.Sprintf("quota=%dG", quotaGB), dataset}, nil
}
