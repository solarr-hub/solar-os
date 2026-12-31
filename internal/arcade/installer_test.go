package arcade

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallModToDirVerifiesSHA512(t *testing.T) {
	jarData := []byte("PK\x03\x04fake-fabric-mod-jar-content")
	sum := sha512.Sum512(jarData)
	goodSHA := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/sodium/version":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id": "v1.0.0",
					"files": []map[string]any{
						{
							"url":      srv.URL + "/files/sodium-0.6.jar",
							"filename": "sodium-0.6.jar",
							"primary":  true,
							"hashes":   map[string]string{"sha512": goodSHA},
						},
					},
				},
			})
		case "/project/badhash/version":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id": "v1.0.0",
					"files": []map[string]any{
						{
							"url":      srv.URL + "/files/sodium-0.6.jar",
							"filename": "corrupt.jar",
							"primary":  true,
							"hashes":   map[string]string{"sha512": "000000deadbeef"},
						},
					},
				},
			})
		case "/files/sodium-0.6.jar":
			_, _ = w.Write(jarData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &ModrinthClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
	modsDir := filepath.Join(t.TempDir(), "mods")

	inst, err := client.InstallModToDir(context.Background(), "sodium", "fabric", "1.21.4", modsDir)
	if err != nil {
		t.Fatalf("InstallModToDir failed: %v", err)
	}
	if inst.Filename != "sodium-0.6.jar" || inst.SHA512 != goodSHA {
		t.Fatalf("unexpected installed mod: %+v", inst)
	}
	if _, err := os.Stat(inst.InstallPath); err != nil {
		t.Fatalf("expected installed jar on disk: %v", err)
	}

	// Corrupt SHA-512 must be rejected and not left on disk
	if _, err := client.InstallModToDir(context.Background(), "badhash", "fabric", "1.21.4", modsDir); err == nil {
		t.Fatalf("expected SHA-512 mismatch error")
	}
	if _, err := os.Stat(filepath.Join(modsDir, "corrupt.jar")); !os.IsNotExist(err) {
		t.Fatalf("corrupt jar should not exist on disk")
	}
}
