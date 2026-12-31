package apps

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/solarr-hub/solar-os/internal/arcade"
)

func TestComposeGenerators(t *testing.T) {
	appYaml := RenderAppCompose(AppManifest{
		ID: "immich", Name: "Immich", Category: "photos", Image: "ghcr.io/immich-app/immich-server:release", Port: 2283, GPUPassthrough: "auto",
	}, "/mnt/tank", "America/Los_Angeles")
	if !strings.Contains(appYaml, "/mnt/tank/solar/appdata/immich:/config") || !strings.Contains(appYaml, "/dev/dri:/dev/dri") {
		t.Fatalf("unexpected app compose:\n%s", appYaml)
	}

	gameYaml := RenderGameCompose(arcade.BuiltinGameBlueprints()[0], "my smp", "/mnt/tank", 8, 25565, "FABRIC")
	if !strings.Contains(gameYaml, "MEMORY=8G") || !strings.Contains(gameYaml, "TYPE=FABRIC") || !strings.Contains(gameYaml, "/mnt/tank/solar/gameservers/my-smp:/data") {
		t.Fatalf("unexpected game compose:\n%s", gameYaml)
	}

	mediaYaml, err := RenderMediaSuiteCompose(filepath.Join("..", "..", "catalog", "stacks", "media-suite", "docker-compose.yml"), "/mnt/tank", "America/Los_Angeles")
	if err != nil {
		t.Fatalf("RenderMediaSuiteCompose failed: %v", err)
	}
	if strings.Contains(mediaYaml, "${SOLAR_DATA_ROOT}") || !strings.Contains(mediaYaml, "/mnt/tank/solar/data:/data") {
		t.Fatalf("expected interpolated TrueNAS pool paths in media-suite compose")
	}

	cfYaml := RenderCloudflaredCompose("eyJ0b2tlbiI6InRlc3QifQ==")
	if !strings.Contains(cfYaml, "cloudflare/cloudflared:latest") || !strings.Contains(cfYaml, "eyJ0b2tlbiI6InRlc3QifQ==") {
		t.Fatalf("unexpected cloudflared compose:\n%s", cfYaml)
	}
}
