package seed

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadExampleSeedAndEncryptRoundtrip(t *testing.T) {
	examplePath := filepath.Join("..", "..", "solar-seed.example.yaml")
	s, err := LoadYAML(examplePath)
	if err != nil {
		t.Fatalf("LoadYAML(%s) failed: %v", examplePath, err)
	}
	if s.Cluster.Name != "home-solar" {
		t.Fatalf("expected cluster name home-solar, got %q", s.Cluster.Name)
	}

	s.Secrets = map[string]string{
		"cloudflare_api_token": "cf-test-secret-token",
		"wireguard_conf":       "[Interface]\nPrivateKey = fakekey\n",
	}

	blob, err := Encrypt(s, "correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}

	// Wrong passphrase must fail cleanly.
	if _, err := Decrypt(blob, "wrong-passphrase"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("expected ErrDecryptFailed on wrong passphrase, got %v", err)
	}

	// Tampered byte must fail GCM authentication.
	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := Decrypt(tampered, "correct-horse-battery-staple"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("expected ErrDecryptFailed on tampered ciphertext, got %v", err)
	}

	// Valid decrypt must restore full structure including encrypted secrets.
	out, err := Decrypt(blob, "correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if out.Secrets["cloudflare_api_token"] != "cf-test-secret-token" {
		t.Fatalf("secret mismatch after roundtrip: %+v", out.Secrets)
	}

	kit := FormatEmergencyRecoveryKit(out, time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC))
	if !strings.Contains(kit, "home-solar") || strings.Contains(kit, "cf-test-secret-token") {
		t.Fatalf("recovery kit should contain cluster summary and never leak secrets:\n%s", kit)
	}
}
