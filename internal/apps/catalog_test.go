package apps

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCatalogAndWrapCustomCompose(t *testing.T) {
	appsList, err := LoadCatalogDirectory(filepath.Join("..", "..", "catalog", "apps"))
	if err != nil {
		t.Fatalf("LoadCatalogDirectory failed: %v", err)
	}
	if len(appsList) < 15 {
		t.Fatalf("expected >= 15 Tier 2 catalog manifests, got %d", len(appsList))
	}

	raw := []byte("services:\n  notes:\n    image: neosmemo/memos:stable\n    volumes:\n      - ./data:/var/opt/memos\n")
	wrapped, err := WrapCustomCompose("my-memos", "/mnt/solar/appdata", raw)
	if err != nil {
		t.Fatalf("WrapCustomCompose failed: %v", err)
	}
	if !strings.Contains(string(wrapped), "/mnt/solar/appdata/my-memos/data:/var/opt/memos") {
		t.Fatalf("expected rewritten ZFS appdata mount, got:\n%s", string(wrapped))
	}
}
