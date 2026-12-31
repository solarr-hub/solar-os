package ripcleaner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBatchScanApplyAndUndo(t *testing.T) {
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	media := filepath.Join(root, "media")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}

	messy := filepath.Join(inbox, "The.Matrix.1999.1080p.AMZN.WEB-DL.DDP5.1.H264-NTb.mkv")
	if err := os.WriteFile(messy, []byte("fake-mkv-payload"), 0o644); err != nil {
		t.Fatal(err)
	}

	plan, err := ScanDirectory(inbox, media)
	if err != nil || len(plan) != 1 {
		t.Fatalf("ScanDirectory failed: err=%v len=%d", err, len(plan))
	}
	if plan[0].CleanTitle != "The Matrix" {
		t.Fatalf("expected 'The Matrix', got %q", plan[0].CleanTitle)
	}

	receipt, err := ApplyPlan(plan, false)
	if err != nil || len(receipt.Moves) != 1 {
		t.Fatalf("ApplyPlan failed: err=%v receipt=%+v", err, receipt)
	}
	if _, err := os.Stat(receipt.Moves[0].To); err != nil {
		t.Fatalf("expected renamed file at %s: %v", receipt.Moves[0].To, err)
	}
	if _, err := os.Stat(messy); !os.IsNotExist(err) {
		t.Fatalf("expected original file to be moved")
	}

	undone, err := UndoBatch(receipt)
	if err != nil || undone != 1 {
		t.Fatalf("UndoBatch failed: undone=%d err=%v", undone, err)
	}
	if _, err := os.Stat(messy); err != nil {
		t.Fatalf("expected original file restored after undo: %v", err)
	}
}
