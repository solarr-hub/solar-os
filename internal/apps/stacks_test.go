package apps

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCuratedStacksRender(t *testing.T) {
	stacks := CuratedStacks()
	if len(stacks) < 6 {
		t.Fatalf("expected at least 6 curated stacks, got %d", len(stacks))
	}
	mediaTpl := filepath.Join("..", "..", "catalog", "stacks", "media-suite", "docker-compose.yml")
	for _, s := range stacks {
		appName, yamlStr, err := RenderCuratedStackCompose(s.ID, "/mnt/tank", "America/Los_Angeles", mediaTpl, nil)
		if err != nil {
			t.Fatalf("RenderCuratedStackCompose(%s) failed: %v", s.ID, err)
		}
		if appName != s.AppName {
			t.Fatalf("stack %s appName mismatch: got %q want %q", s.ID, appName, s.AppName)
		}
		if !strings.Contains(yamlStr, "services:") || !strings.Contains(yamlStr, "/mnt/tank/solar/") {
			t.Fatalf("stack %s missing expected compose services/paths:\n%s", s.ID, yamlStr)
		}
	}
	if _, _, err := RenderCuratedStackCompose("unknown-stack", "/mnt/tank", "UTC", mediaTpl, nil); err == nil {
		t.Fatalf("expected error for unknown curated stack")
	}
}
