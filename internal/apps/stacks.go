package apps

import (
	"fmt"
	"os"
	"strings"
)

// CuratedStack defines a 1-click multi-app Docker Compose stack users can deploy straight from SolarOS.
type CuratedStack struct {
	ID          string   `json:"id"`
	AppName     string   `json:"app_name"`
	Name        string   `json:"name"`
	Replaces    string   `json:"replaces"`
	Description string   `json:"description"`
	Icons       []string `json:"icons"`
	Apps        []string `json:"apps"`
	Ports       []string `json:"ports"`
	Accent      string   `json:"accent"`
}

// CuratedStacks returns the flagship 1-click pre-wired server stacks shown in the SolarOS Stacks gallery.
func CuratedStacks() []CuratedStack {
	return []CuratedStack{
		{
			ID:          "media-suite",
			AppName:     "solar-media-suite",
			Name:        "Movies, TV & Music Suite",
			Replaces:    "Netflix · Spotify · YouTube Premium",
			Description: "Jellyfin, Solar Media, Seerr requests, Pinchflat YouTube archiver, Qui + qBittorrent locked behind your VPN, and Prowlarr/Radarr/Sonarr/Lidarr/Bazarr.",
			Icons:       []string{"solar-media", "jellyfin", "seerr", "pinchflat", "qui", "prowlarr", "radarr", "sonarr"},
			Apps:        []string{"Solar Media", "Jellyfin", "Seerr", "Pinchflat", "Qui", "qBittorrent (VPN)", "Prowlarr", "Radarr", "Sonarr", "Lidarr", "Bazarr", "Profilarr"},
			Ports:       []string{":8097", ":8096", ":5055", ":8945", ":7476"},
			Accent:      "#f59e0b",
		},
		{
			ID:          "photos-stack",
			AppName:     "immich",
			Name:        "Private Photo Backup",
			Replaces:    "Google Photos · iCloud Photos",
			Description: "Full multi-container Immich stack with automatic phone backup, face & keyword AI search, Valkey cache, and VectorChord Postgres.",
			Icons:       []string{"immich"},
			Apps:        []string{"Immich Server", "Immich AI ML", "Valkey", "Postgres VectorChord"},
			Ports:       []string{":2283"},
			Accent:      "#ec4899",
		},
		{
			ID:          "ai-chat-stack",
			AppName:     "solar-ai-chat",
			Name:        "Private Local AI Chat",
			Replaces:    "ChatGPT Plus · Claude Pro",
			Description: "Run private open-weight LLMs (Llama, Qwen, Gemma, DeepSeek) locally with Ollama pre-wired into a sleek Open WebUI chat interface.",
			Icons:       []string{"ollama", "open-webui"},
			Apps:        []string{"Ollama", "Open WebUI"},
			Ports:       []string{":3000", ":11434"},
			Accent:      "#8b5cf6",
		},
		{
			ID:          "privacy-stack",
			AppName:     "solar-privacy",
			Name:        "Ad-Blocking & Passwords",
			Replaces:    "1Password · Paid Adblockers",
			Description: "Network-wide ad & tracker blocking with AdGuard Home, private Bitwarden-compatible Vaultwarden passwords, and Pocket ID passkey SSO.",
			Icons:       []string{"adguard-home", "vaultwarden", "pocket-id"},
			Apps:        []string{"AdGuard Home", "Vaultwarden", "Pocket ID"},
			Ports:       []string{":3080", ":8222", ":1411"},
			Accent:      "#10b981",
		},
		{
			ID:          "docs-cloud-stack",
			AppName:     "solar-docs-cloud",
			Name:        "Paperless Docs & Sync",
			Replaces:    "Evernote · Dropbox · Pocket",
			Description: "Turn PDFs and scanned receipts into a searchable archive with Paperless-ngx plus real-time cross-device folder sync with Syncthing.",
			Icons:       []string{"paperless-ngx", "syncthing", "hoarder"},
			Apps:        []string{"Paperless-ngx", "Syncthing", "Redis"},
			Ports:       []string{":8001", ":8384"},
			Accent:      "#3b82f6",
		},
		{
			ID:          "home-stack",
			AppName:     "solar-home-life",
			Name:        "Smart Home & Kitchen",
			Replaces:    "Smart-Home Clouds · Recipe Apps",
			Description: "Local smart-home automation with Home Assistant, self-hosted recipe & meal planning with Mealie, and Uptime Kuma status alerts.",
			Icons:       []string{"home-assistant", "mealie", "uptime-kuma"},
			Apps:        []string{"Home Assistant", "Mealie", "Uptime Kuma"},
			Ports:       []string{":8123", ":9925", ":3001"},
			Accent:      "#06b6d4",
		},
	}
}

// RenderCuratedStackCompose produces a ready-to-deploy TrueNAS SCALE Custom App Docker Compose YAML for a curated stack.
func RenderCuratedStackCompose(stackID, poolMount, tz, mediaTemplate string, vpn *WireGuardConfig) (appName string, composeYAML string, err error) {
	mount := strings.TrimRight(strings.TrimSpace(poolMount), "/")
	if mount == "" {
		mount = "/mnt/tank"
	}
	if strings.TrimSpace(tz) == "" {
		tz = "America/Los_Angeles"
	}

	switch strings.ToLower(strings.TrimSpace(stackID)) {
	case "media-suite":
		y, err := RenderMediaSuiteComposeWithVPN(mediaTemplate, mount, tz, vpn)
		return "solar-media-suite", y, err
	case "photos-stack":
		return "immich", RenderImmichCompose(mount, tz), nil
	case "ai-chat-stack":
		gpuBlock := ""
		if _, err := os.Stat("/dev/dri/renderD128"); err == nil {
			gpuBlock = "    devices:\n      - /dev/dri:/dev/dri\n"
		}
		return "solar-ai-chat", fmt.Sprintf(`services:
  ollama:
    image: ollama/ollama:latest
    container_name: solar-ollama
    restart: unless-stopped
    ports:
      - "11434:11434"
    volumes:
      - %s/solar/appdata/ollama:/root/.ollama
%s
  open-webui:
    image: ghcr.io/open-webui/open-webui:main
    container_name: solar-open-webui
    restart: unless-stopped
    depends_on:
      - ollama
    environment:
      - TZ=%s
      - OLLAMA_BASE_URL=http://ollama:11434
    ports:
      - "3000:8080"
    volumes:
      - %s/solar/appdata/open-webui:/app/backend/data
`, mount, gpuBlock, tz, mount), nil
	case "privacy-stack":
		return "solar-privacy", fmt.Sprintf(`services:
  adguard-home:
    image: adguard/adguardhome:latest
    container_name: solar-adguard
    restart: unless-stopped
    ports:
      - "3080:3000"
      - "3081:80"
    volumes:
      - %s/solar/appdata/adguard-home/work:/opt/adguardhome/work
      - %s/solar/appdata/adguard-home/conf:/opt/adguardhome/conf

  vaultwarden:
    image: vaultwarden/server:latest
    container_name: solar-vaultwarden
    restart: unless-stopped
    environment:
      - TZ=%s
    ports:
      - "8222:80"
    volumes:
      - %s/solar/appdata/vaultwarden:/data

  pocket-id:
    image: ghcr.io/pocket-id/pocket-id:latest
    container_name: solar-pocket-id
    restart: unless-stopped
    environment:
      - TZ=%s
      - APP_URL=http://localhost:1411
    ports:
      - "1411:1411"
    volumes:
      - %s/solar/appdata/pocket-id:/app/data
`, mount, mount, tz, mount, tz, mount), nil
	case "docs-cloud-stack":
		return "solar-docs-cloud", fmt.Sprintf(`services:
  paperless-redis:
    image: docker.io/valkey/valkey:8-bookworm
    container_name: solar-paperless-redis
    restart: unless-stopped

  paperless-ngx:
    image: ghcr.io/paperless-ngx/paperless-ngx:latest
    container_name: solar-paperless
    restart: unless-stopped
    depends_on:
      - paperless-redis
    environment:
      - TZ=%s
      - PAPERLESS_REDIS=redis://paperless-redis:6379
      - PAPERLESS_TIME_ZONE=%s
      - PAPERLESS_OCR_LANGUAGE=eng
    ports:
      - "8001:8000"
    volumes:
      - %s/solar/appdata/paperless/data:/usr/src/paperless/data
      - %s/solar/documents:/usr/src/paperless/media
      - %s/solar/documents/consume:/usr/src/paperless/consume

  syncthing:
    image: lscr.io/linuxserver/syncthing:latest
    container_name: solar-syncthing
    restart: unless-stopped
    environment:
      - PUID=1000
      - PGID=1000
      - TZ=%s
    ports:
      - "8384:8384"
      - "22000:22000/tcp"
      - "22000:22000/udp"
    volumes:
      - %s/solar/appdata/syncthing:/config
      - %s/solar/documents:/data/documents
`, tz, tz, mount, mount, mount, tz, mount, mount), nil
	case "home-stack":
		return "solar-home-life", fmt.Sprintf(`services:
  home-assistant:
    image: ghcr.io/home-assistant/home-assistant:stable
    container_name: solar-home-assistant
    restart: unless-stopped
    environment:
      - TZ=%s
    ports:
      - "8123:8123"
    volumes:
      - %s/solar/appdata/home-assistant:/config

  mealie:
    image: ghcr.io/mealie-recipes/mealie:latest
    container_name: solar-mealie
    restart: unless-stopped
    environment:
      - TZ=%s
      - ALLOW_SIGNUP=true
    ports:
      - "9925:9000"
    volumes:
      - %s/solar/appdata/mealie:/app/data

  uptime-kuma:
    image: louislam/uptime-kuma:1
    container_name: solar-uptime-kuma
    restart: unless-stopped
    ports:
      - "3001:3001"
    volumes:
      - %s/solar/appdata/uptime-kuma:/app/data
`, tz, mount, tz, mount, mount), nil
	default:
		return "", "", fmt.Errorf("unknown curated stack %q", stackID)
	}
}
