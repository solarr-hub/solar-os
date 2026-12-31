package apps

import (
	"fmt"
	"os"
	"strings"

	"github.com/solarr-hub/solar-os/internal/arcade"
)

// RenderAppCompose builds a clean TrueNAS SCALE Custom App Docker Compose YAML from a Tier 2 AppManifest.
func RenderAppCompose(m AppManifest, poolMount, tz string) string {
	if strings.TrimSpace(poolMount) == "" {
		poolMount = "/mnt/tank"
	}
	if strings.TrimSpace(tz) == "" {
		tz = "America/Los_Angeles"
	}
	if strings.EqualFold(m.ID, "immich") {
		return RenderImmichCompose(poolMount, tz)
	}
	mount := strings.TrimRight(poolMount, "/")
	var b strings.Builder
	b.WriteString("services:\n")
	fmt.Fprintf(&b, "  %s:\n", sanitizeServiceName(m.ID))
	fmt.Fprintf(&b, "    image: %s\n", m.Image)
	fmt.Fprintf(&b, "    container_name: solar-%s\n", sanitizeServiceName(m.ID))
	b.WriteString("    restart: unless-stopped\n")
	b.WriteString("    environment:\n")
	fmt.Fprintf(&b, "      - TZ=%s\n", tz)
	b.WriteString("      - PUID=1000\n")
	b.WriteString("      - PGID=1000\n")
	for k, v := range m.EnvDefaults {
		fmt.Fprintf(&b, "      - %s=%s\n", k, v)
	}
	if m.Port > 0 {
		cPort := m.ContainerPort
		if cPort <= 0 {
			cPort = m.Port
		}
		b.WriteString("    ports:\n")
		fmt.Fprintf(&b, "      - \"%d:%d\"\n", m.Port, cPort)
	}
	b.WriteString("    volumes:\n")
	fmt.Fprintf(&b, "      - %s/solar/appdata/%s:/config\n", mount, sanitizeServiceName(m.ID))
	if m.Category == "photos" {
		fmt.Fprintf(&b, "      - %s/solar/photos:/photos\n", mount)
	}
	if m.Category == "media" {
		fmt.Fprintf(&b, "      - %s/solar/data:/data\n", mount)
	}
	if m.GPUPassthrough == "auto" {
		if _, err := os.Stat("/dev/dri/renderD128"); err == nil {
			b.WriteString("    devices:\n")
			b.WriteString("      - /dev/dri:/dev/dri\n")
		}
	}
	return b.String()
}

// RenderImmichCompose produces a complete self-contained Immich stack (server + ML + Valkey + Postgres).
func RenderImmichCompose(poolMount, tz string) string {
	mount := strings.TrimRight(poolMount, "/")
	if mount == "" {
		mount = "/mnt/tank"
	}
	if strings.TrimSpace(tz) == "" {
		tz = "America/Los_Angeles"
	}
	return fmt.Sprintf(`services:
  immich-server:
    container_name: solar-immich-server
    image: ghcr.io/immich-app/immich-server:release
    restart: unless-stopped
    ports:
      - "2283:2283"
    environment:
      - TZ=%s
      - DB_HOSTNAME=immich-postgres
      - DB_USERNAME=postgres
      - DB_PASSWORD=solar_immich_local_db
      - DB_DATABASE_NAME=immich
      - REDIS_HOSTNAME=immich-redis
      - IMMICH_MEDIA_LOCATION=/data
    volumes:
      - %s/solar/photos:/data
    depends_on:
      - immich-redis
      - immich-postgres

  immich-machine-learning:
    container_name: solar-immich-ml
    image: ghcr.io/immich-app/immich-machine-learning:release
    restart: unless-stopped
    environment:
      - TZ=%s
    volumes:
      - %s/solar/appdata/immich/cache:/cache

  immich-redis:
    container_name: solar-immich-redis
    image: docker.io/valkey/valkey:8-bookworm
    restart: unless-stopped

  immich-postgres:
    container_name: solar-immich-postgres
    image: ghcr.io/immich-app/postgres:14-vectorchord0.4.3-pgvectors0.2.0
    restart: unless-stopped
    environment:
      - POSTGRES_PASSWORD=solar_immich_local_db
      - POSTGRES_USER=postgres
      - POSTGRES_DB=immich
      - POSTGRES_INITDB_ARGS=--data-checksums
    volumes:
      - %s/solar/appdata/immich/pgdata:/var/lib/postgresql/data
`, tz, mount, tz, mount, mount)
}

// RenderGameCompose generates a clean TrueNAS SCALE Docker Compose YAML for any of SolarOS's 20+ game servers.
func RenderGameCompose(g arcade.GameBlueprint, serverName, poolMount string, ramGB, port int, mcType string) string {
	if strings.TrimSpace(poolMount) == "" {
		poolMount = "/mnt/tank"
	}
	if ramGB <= 0 {
		ramGB = g.RecommendedRAM / 1024
		if ramGB <= 0 {
			ramGB = 4
		}
	}
	if port <= 0 {
		port = g.DefaultPort
	}
	svc := sanitizeServiceName(serverName)
	if svc == "" {
		svc = sanitizeServiceName(g.ID)
	}
	mount := strings.TrimRight(poolMount, "/")

	var b strings.Builder
	b.WriteString("services:\n")
	fmt.Fprintf(&b, "  %s:\n", svc)
	fmt.Fprintf(&b, "    image: %s\n", g.Image)
	fmt.Fprintf(&b, "    container_name: solar-game-%s\n", svc)
	b.WriteString("    restart: unless-stopped\n")
	b.WriteString("    environment:\n")
	b.WriteString("      - EULA=TRUE\n")
	fmt.Fprintf(&b, "      - MEMORY=%dG\n", ramGB)
	if strings.HasPrefix(g.ID, "minecraft-java") {
		if strings.TrimSpace(mcType) == "" {
			mcType = "FABRIC"
		}
		fmt.Fprintf(&b, "      - TYPE=%s\n", strings.ToUpper(mcType))
	}
	b.WriteString("    ports:\n")
	switch strings.ToLower(g.Protocol) {
	case "tcp":
		fmt.Fprintf(&b, "      - \"%d:%d/tcp\"\n", port, g.DefaultPort)
	case "udp":
		fmt.Fprintf(&b, "      - \"%d:%d/udp\"\n", port, g.DefaultPort)
	default:
		fmt.Fprintf(&b, "      - \"%d:%d/tcp\"\n", port, g.DefaultPort)
		fmt.Fprintf(&b, "      - \"%d:%d/udp\"\n", port, g.DefaultPort)
	}
	b.WriteString("    volumes:\n")
	fmt.Fprintf(&b, "      - %s/solar/gameservers/%s:/data\n", mount, svc)
	return b.String()
}

// RenderMediaSuiteCompose loads catalog/stacks/media-suite/docker-compose.yml and interpolates
// the target TrueNAS pool paths so it deploys cleanly as a single TrueNAS SCALE Custom App.
func RenderMediaSuiteCompose(templatePath, poolMount, tz string) (string, error) {
	return RenderMediaSuiteComposeWithVPN(templatePath, poolMount, tz, nil)
}

// RenderMediaSuiteComposeWithVPN renders the Full Media Stack with either custom WireGuard wg0.conf
// or native Gluetun provider credentials (e.g. PIA / NordVPN / Surfshark).
func RenderMediaSuiteComposeWithVPN(templatePath, poolMount, tz string, vpn *WireGuardConfig) (string, error) {
	raw, err := os.ReadFile(templatePath)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(poolMount) == "" {
		poolMount = "/mnt/tank"
	}
	if strings.TrimSpace(tz) == "" {
		tz = "America/Los_Angeles"
	}
	mount := strings.TrimRight(poolMount, "/")
	provider := "custom"
	vpnType := "wireguard"
	wgPath := mount + "/solar/appdata/gluetun/wg0.conf"

	if vpn != nil {
		if vpn.Mode == "openvpn_creds" {
			vpnType = "openvpn"
			if vpn.GluetunProvider != "" {
				provider = vpn.GluetunProvider
			}
		} else {
			// Custom wg0.conf always uses Gluetun's custom wireguard provider so it reads /gluetun/wireguard/wg0.conf directly.
			provider = "custom"
			vpnType = "wireguard"
			if vpn.SavedPath != "" {
				wgPath = vpn.SavedPath
			}
		}
	}

	replacer := strings.NewReplacer(
		"${PUID}", "1000",
		"${PGID}", "1000",
		"${TZ}", tz,
		"${SOLAR_DATA_ROOT}", mount+"/solar/data",
		"${SOLAR_APPDATA_ROOT}", mount+"/solar/appdata",
		"${VPN_SERVICE_PROVIDER}", provider,
		"${VPN_TYPE}", vpnType,
		"${WIREGUARD_CONF_PATH}", wgPath,
	)
	rendered := replacer.Replace(string(raw))

	// When using provider credentials (OpenVPN) instead of a wg0.conf file, inject env_file cleanly into gluetun.
	if vpn != nil && vpn.Mode == "openvpn_creds" && vpn.SavedPath != "" {
		rendered = strings.Replace(
			rendered,
			"      - "+wgPath+":/gluetun/wireguard/wg0.conf:ro\n",
			"",
			1,
		)
		rendered = strings.Replace(
			rendered,
			"      - VPN_TYPE=openvpn\n",
			fmt.Sprintf("      - VPN_TYPE=openvpn\n    env_file:\n      - %s\n", vpn.SavedPath),
			1,
		)
	}
	return rendered, nil
}

// RenderCloudflaredCompose builds a minimal cloudflared connector container for 1-click deployment on TrueNAS SCALE.
func RenderCloudflaredCompose(tunnelToken string) string {
	return fmt.Sprintf(`services:
  cloudflared:
    image: cloudflare/cloudflared:latest
    container_name: solar-cloudflared
    restart: unless-stopped
    command: tunnel --no-autoupdate run --token %s
`, strings.TrimSpace(tunnelToken))
}

func sanitizeServiceName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == '_' || r == ' ' {
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}
