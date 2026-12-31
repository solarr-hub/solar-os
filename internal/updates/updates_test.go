package updates

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

func TestZFSSafeKernelGateAndBinaryChecksum(t *testing.T) {
	dkmsOK := "zfs/2.2.7, 6.1.0-28-amd64, x86_64: installed\nzfs/2.2.7, 6.1.0-31-amd64, x86_64: installed\n"
	if err := VerifyZFSSafeForKernel(dkmsOK, "6.1.0-31-amd64"); err != nil {
		t.Fatalf("expected ZFS kernel check to pass, got %v", err)
	}
	if err := VerifyZFSSafeForKernel(dkmsOK, "6.12.0-1-amd64"); !errors.Is(err, ErrZFSModuleMissing) {
		t.Fatalf("expected ErrZFSModuleMissing for unbuilt kernel, got %v", err)
	}

	data := []byte("solar-hub-binary-v0.2.0")
	sum := sha256.Sum256(data)
	goodHex := hex.EncodeToString(sum[:])
	if err := VerifyBinaryChecksum(data, goodHex); err != nil {
		t.Fatalf("expected valid checksum to pass, got %v", err)
	}
	if err := VerifyBinaryChecksum(data, "deadbeef"); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
}
