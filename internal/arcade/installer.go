package arcade

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type InstalledMod struct {
	ProjectID   string `json:"project_id"`
	VersionID   string `json:"version_id"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA512      string `json:"sha512"`
	InstallPath string `json:"install_path"`
}

// InstallModToDir resolves the latest matching Modrinth build, downloads the .jar,
// verifies its SHA-512 hash, and atomically installs it into destDir.
func (c *ModrinthClient) InstallModToDir(ctx context.Context, projectID, loader, gameVersion, destDir string) (InstalledMod, error) {
	if strings.TrimSpace(projectID) == "" {
		return InstalledMod{}, errors.New("project_id is required")
	}
	if strings.TrimSpace(destDir) == "" {
		return InstalledMod{}, errors.New("destination mods directory is required")
	}

	mf, err := c.ResolveLatestFile(ctx, projectID, loader, gameVersion)
	if err != nil && strings.TrimSpace(gameVersion) != "" {
		// Graceful fallback: latest release for that loader if exact patch version has no build
		mf, err = c.ResolveLatestFile(ctx, projectID, loader, "")
	}
	if err != nil {
		return InstalledMod{}, err
	}
	if mf.DownloadURL == "" || mf.Filename == "" {
		return InstalledMod{}, errors.New("modrinth returned empty download URL or filename")
	}

	cleanName := filepath.Base(mf.Filename)
	if cleanName == "." || cleanName == ".." || strings.ContainsAny(cleanName, `/\`) {
		return InstalledMod{}, fmt.Errorf("unsafe mod filename %q", mf.Filename)
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return InstalledMod{}, fmt.Errorf("create mods dir: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mf.DownloadURL, nil)
	if err != nil {
		return InstalledMod{}, err
	}
	req.Header.Set("User-Agent", "SolarOS-Arcade/0.5 (+https://github.com/solarr-hub/solar-os)")
	resp, err := c.client().Do(req)
	if err != nil {
		return InstalledMod{}, fmt.Errorf("download mod %s: %w", cleanName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return InstalledMod{}, fmt.Errorf("mod download returned HTTP %d", resp.StatusCode)
	}

	finalPath := filepath.Join(destDir, cleanName)
	tmpPath := finalPath + ".solar-tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return InstalledMod{}, err
	}

	hasher := sha512.New()
	n, copyErr := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, 256<<20))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return InstalledMod{}, copyErr
		}
		return InstalledMod{}, closeErr
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if mf.SHA512 != "" && !strings.EqualFold(actualSHA, mf.SHA512) {
		_ = os.Remove(tmpPath)
		return InstalledMod{}, fmt.Errorf("SHA-512 mismatch for %s: expected %s, got %s", cleanName, mf.SHA512, actualSHA)
	}

	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return InstalledMod{}, err
	}

	return InstalledMod{
		ProjectID:   projectID,
		VersionID:   mf.VersionID,
		Filename:    cleanName,
		SizeBytes:   n,
		SHA512:      actualSHA,
		InstallPath: finalPath,
	}, nil
}
