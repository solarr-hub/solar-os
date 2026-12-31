package ripcleaner

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var videoExts = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true,
	".avi": true, ".mov": true, ".ts": true, ".m2ts": true,
}

type BatchPlanItem struct {
	SourcePath      string  `json:"source_path"`
	RelativeSource  string  `json:"relative_source"`
	TargetRelPath   string  `json:"target_rel_path"`
	TargetFullPath  string  `json:"target_full_path"`
	CleanTitle      string  `json:"clean_title"`
	IsTV            bool    `json:"is_tv"`
	Resolution      string  `json:"resolution,omitempty"`
	SizeBytes       int64   `json:"size_bytes"`
	Confidence      float64 `json:"confidence"`
	RequiresApprove bool    `json:"requires_approval"`
	AlreadyClean    bool    `json:"already_clean"`
}

type MoveRecord struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type BatchReceipt struct {
	BatchID   string       `json:"batch_id"`
	AppliedAt string       `json:"applied_at"`
	Moves     []MoveRecord `json:"moves"`
	Skipped   []string     `json:"skipped,omitempty"`
}

// ScanDirectory walks sourceDir for video files and builds a non-destructive rename preview into targetMediaRoot.
func ScanDirectory(sourceDir, targetMediaRoot string) ([]BatchPlanItem, error) {
	srcAbs, err := filepath.Abs(strings.TrimSpace(sourceDir))
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(srcAbs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", srcAbs)
	}
	if strings.TrimSpace(targetMediaRoot) == "" {
		targetMediaRoot = srcAbs
	}
	targetRootAbs, err := filepath.Abs(targetMediaRoot)
	if err != nil {
		return nil, err
	}

	var items []BatchPlanItem
	err = filepath.WalkDir(srcAbs, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && path != srcAbs {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if !videoExts[ext] {
			return nil
		}
		rel, _ := filepath.Rel(srcAbs, path)
		fi, err := d.Info()
		var sz int64
		if err == nil {
			sz = fi.Size()
		}
		parsed := CleanFilename(d.Name(), "")
		// ProposedPath starts with /data/media/...; strip leading /data/media/ to root cleanly under targetRootAbs
		cleanRel := strings.TrimPrefix(parsed.ProposedPath, "/data/media/")
		cleanRel = filepath.FromSlash(cleanRel)
		fullTarget := filepath.Join(targetRootAbs, cleanRel)

		items = append(items, BatchPlanItem{
			SourcePath:      path,
			RelativeSource:  filepath.ToSlash(rel),
			TargetRelPath:   filepath.ToSlash(cleanRel),
			TargetFullPath:  fullTarget,
			CleanTitle:      parsed.CleanTitle,
			IsTV:            parsed.IsTV,
			Resolution:      parsed.Resolution,
			SizeBytes:       sz,
			Confidence:      parsed.Confidence,
			RequiresApprove: parsed.RequiresApprove,
			AlreadyClean:    filepath.Clean(path) == filepath.Clean(fullTarget),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ApplyPlan executes planned renames safely without ever overwriting an existing destination file.
func ApplyPlan(items []BatchPlanItem, includeLowConfidence bool) (BatchReceipt, error) {
	idBytes := make([]byte, 6)
	_, _ = rand.Read(idBytes)
	receipt := BatchReceipt{
		BatchID:   "rip-" + hex.EncodeToString(idBytes),
		AppliedAt: time.Now().UTC().Format(time.RFC3339),
		Moves:     []MoveRecord{},
		Skipped:   []string{},
	}

	for _, it := range items {
		if it.AlreadyClean {
			continue
		}
		if it.RequiresApprove && !includeLowConfidence {
			receipt.Skipped = append(receipt.Skipped, it.SourcePath+" (low confidence)")
			continue
		}
		if _, err := os.Stat(it.SourcePath); err != nil {
			receipt.Skipped = append(receipt.Skipped, it.SourcePath+" (missing)")
			continue
		}
		if _, err := os.Stat(it.TargetFullPath); err == nil {
			// Safety invariant: never overwrite an existing file
			receipt.Skipped = append(receipt.Skipped, it.TargetFullPath+" (already exists)")
			continue
		}
		if err := os.MkdirAll(filepath.Dir(it.TargetFullPath), 0o755); err != nil {
			return receipt, fmt.Errorf("mkdir for %s: %w", it.TargetFullPath, err)
		}
		if err := safeMoveFile(it.SourcePath, it.TargetFullPath); err != nil {
			return receipt, fmt.Errorf("move %s -> %s: %w", it.SourcePath, it.TargetFullPath, err)
		}
		receipt.Moves = append(receipt.Moves, MoveRecord{From: it.SourcePath, To: it.TargetFullPath})
	}
	return receipt, nil
}

// UndoBatch reverses every move recorded in receipt in reverse order without overwriting newer files.
func UndoBatch(receipt BatchReceipt) (int, error) {
	if len(receipt.Moves) == 0 {
		return 0, errors.New("batch contains no recorded moves to undo")
	}
	undone := 0
	for i := len(receipt.Moves) - 1; i >= 0; i-- {
		m := receipt.Moves[i]
		if _, err := os.Stat(m.To); err != nil {
			continue
		}
		if _, err := os.Stat(m.From); err == nil {
			return undone, fmt.Errorf("refusing to overwrite existing file at original path %s", m.From)
		}
		if err := os.MkdirAll(filepath.Dir(m.From), 0o755); err != nil {
			return undone, err
		}
		if err := safeMoveFile(m.To, m.From); err != nil {
			return undone, err
		}
		undone++
	}
	return undone, nil
}

func safeMoveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-device fallback: stream copy -> sync -> rename -> delete original
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	tmp := dst + ".solar-move"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		_ = in.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = in.Close()
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	_ = in.Close()
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Remove(src)
}
