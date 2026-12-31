package updates

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrZFSModuleMissing = errors.New("kernel update blocked: OpenZFS kernel module not built for target kernel")
	ErrChecksumMismatch = errors.New("release binary SHA-256 verification failed")
)

// VerifyZFSSafeForKernel inspects `dkms status` output to guarantee OpenZFS is installed
// for the target Linux kernel before SolarOS allows a reboot into that kernel.
func VerifyZFSSafeForKernel(dkmsOutput, targetKernel string) error {
	target := strings.TrimSpace(targetKernel)
	if target == "" {
		return errors.New("target kernel version is empty")
	}
	for _, line := range strings.Split(dkmsOutput, "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "zfs") && strings.Contains(line, target) && strings.Contains(lower, "installed") {
			return nil
		}
	}
	return fmt.Errorf("%w (%s)", ErrZFSModuleMissing, target)
}

// VerifyBinaryChecksum validates downloaded GitHub Release binaries against their published SHA-256 digest.
func VerifyBinaryChecksum(payload []byte, expectedHex string) error {
	sum := sha256.Sum256(payload)
	got := hex.EncodeToString(sum[:])
	if !strings.EqualFold(got, strings.TrimSpace(expectedHex)) {
		return fmt.Errorf("%w: got %s expected %s", ErrChecksumMismatch, got, expectedHex)
	}
	return nil
}
