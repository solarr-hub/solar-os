# 03 — App Catalog, Auto-Wiring, Custom Media UI, Anywhere Relay, Game Mods, Any-VM & Buddy Backup (Technical Spec)

This document contains the exact schemas, API wiring sequences, and algorithms required to implement every user-facing feature in SolarOS.

---

## 1. Docker Architecture & 3-Tier Scalable Catalog

**Hard Rule:** Managed Docker (Compose v2) runs all apps, media stacks, and game servers; Incus (KVM) runs full OS VMs; pure Debian runs ZFS, Samba/NFS, Caddy, and `solar-hub`/`solar-agent`.

### Tier 2 Declarative App Blueprint Schema (`catalog/apps/<id>/manifest.yaml`)
Adding any new app (out of 150+ community apps) requires one clean YAML file:

```yaml
schema_version: 1
id: "immich"
name: "Immich"
category: "photos"            # media | photos | productivity | files | monitoring | finance | games | networking | ai | security
tier: 2                       # 1 = First-Boot Stack, 2 = Catalog App
description: "Self-hosted photo and video backup with local ML search."
preferred_node_role: "storage-hub"
ml_offload_role: "ai-compute" # Optional: auto-route heavy ML/GPU containers to AI PC node
expose_public_default: false  # Security invariant: admin/*arr apps ALWAYS false
default_subdomain: "photos"
healthcheck:
  url: "http://127.0.0.1:2283/api/server/ping"
  timeout_seconds: 60
storage:
  datasets:
    - name: "appdata/immich"
      snapshot_on_update: true
    - name: "photos"
      mount: "/usr/src/app/upload"
gpu_passthrough: "auto"       # none | auto (/dev/dri or nvidia runtime)
cloudflare_tunnel_overrides:
  chunked_upload_mb: 95       # Prevents 100 MB Cloudflare free-tier upload failures
migrations:
  - from_version: "1.x"
    to_version: "2.x"
    script: "migrations/v1_to_v2.sh"
```

### Tier 3 "Import Any Docker Compose" Wrapper
When a user pastes any raw `docker-compose.yml`:
1. SolarOS parses services/volumes/ports via Go YAML parser.
2. Rewrites relative bind mounts to `/mnt/solar/appdata/<custom-id>/...` (inside a dedicated ZFS dataset so snapshots & rollbacks still work!).
3. Registers the custom stack in `installed_stacks` so it appears in the Command Deck with 1-click **Solar Anywhere** domain toggling and **Uptime Kuma** health monitoring.

### First-Boot Quick-Setup Bundles (Tier 1)
1. **Full Media Stack:** `jellyfin`, `fladder` (+ custom `web/media-ui`), `seerr`, `prowlarr`, `radarr`, `sonarr`, `lidarr`, `bazarr`, `profilarr`, `qbittorrent` + `qui` + `gluetun` (WireGuard kill-switch), `byparr`, `unpackerr`, `pinchflat` (YouTube/Podcast archiver w/ SponsorBlock), `arm` (Automatic Ripping Machine), `swiparr` (Messer Swipe), `wizarr`, `jellystat`, `maintainerr`.
2. **Photos, Files & Everyday Life:** `immich`, `karakeep` (Hoarder), `paperless-ngx`, `syncthing`, `homebox`, `pairdrop`, `convertx`, `mealie`, `actual-budget`, `lubelogger`, `warracker`, `filebrowser`.
3. **Gaming & Streaming:** Moddable Game Servers (20+ templates), `romm`, `wolf` (Games on Whales GPU streaming on AI PC).
4. **Security, SSO & Server Health:** `pocket-id` (Passkey SSO), `vaultwarden`, `adguard-home`, `beszel`, `scrutiny`, `peanut`, `uptime-kuma`, `dozzle`, `openspeedtest`.
5. **Local AI Hub (AI PC Node):** SolarOS Hybrid AI Search + `ollama` + `open-webui` + optional `frigate` + `n8n`.

---

## 2. Automatic Media Stack API Cross-Wirer (`internal/apps/autowire.go`)

> **Goal:** After deploying `media-suite`, **zero manual API key copy-pasting or folder configuration**. The user ONLY drops in their own WireGuard `.conf` and adds their own indexers in Prowlarr. *(SolarOS ships zero preloaded indexers or copyrighted links.)*

### Exact Auto-Wiring State Machine (Executed After `docker compose up -d`)
```text
Step 1: Wait for healthy startup & extract generated API keys
  - Poll up to 90s for `/mnt/solar/appdata/{prowlarr,radarr,sonarr,lidarr}/config.xml`
  - Parse `<ApiKey>...</ApiKey>` from each XML file.
  - Extract Bazarr API key from `/mnt/solar/appdata/bazarr/config/config.yaml` (`auth.apikey`).

Step 2: Configure qBittorrent & Verify Gluetun Kill-Switch
  - Verify Gluetun public IP != Host WAN IP (`GET http://gluetun:8000/v1/publicip/ip`).
  - Configure qBittorrent (`/config/qBittorrent/qBittorrent.conf` + WebUI API `/api/v2/app/setPreferences`):
      * save_path = "/data/downloads/complete"
      * temp_path = "/data/downloads/incomplete"
      * temp_path_enabled = true
      * bypass_auth_subnet_whitelist = "172.16.0.0/12,10.0.0.0/8" (Docker internal subnet)
      * create categories: movies, tv, music
  - Register qBittorrent instance (`http://gluetun:8080`) in `qui` automatically.

Step 3: Configure Radarr, Sonarr & Lidarr (via `/api/v3/...` with `X-Api-Key`)
  - POST `/api/v3/rootfolder` -> `/data/media/movies` (Radarr), `/data/media/tv` (Sonarr), `/data/media/music` (Lidarr)
  - PUT `/api/v3/config/mediamanagement` -> `copyUsingHardlinks: true`
  - POST `/api/v3/downloadclient` -> implementation: `QBittorrent`, host: `gluetun`, port: `8080`, category: respective media type

Step 4: Wire Prowlarr -> Radarr, Sonarr, Lidarr & Byparr (via `/api/v1/...`)
  - POST `/api/v1/applications` for Radarr (`http://radarr:7878`), Sonarr (`http://sonarr:8989`), Lidarr (`http://lidarr:8686`) with extracted API keys & syncLevel `fullSync`
  - POST `/api/v1/indexerProxy` -> FlareSolverr-compatible proxy pointing to `http://byparr:8191`

Step 5: Wire Bazarr -> Radarr & Sonarr
  - Update Bazarr settings (`use_radarr: true`, `radarr.ip: radarr`, `radarr.apikey`, `use_sonarr: true`, `sonarr.ip: sonarr`, `sonarr.apikey`) + restart Bazarr.

Step 6: Headless Jellyfin Initialization & Hardware Transcoding
  - Complete `/Startup/Configuration`, `/Startup/User` (matching SolarOS admin user), and `/Startup/Complete` via Jellyfin API (`http://jellyfin:8096`).
  - POST `/Library/VirtualFolders` for Movies (`/data/media/movies`), TV Shows (`/data/media/tv`), Music (`/data/media/music`), YouTube (`/data/media/youtube`).
  - Auto-detect `/dev/dri/renderD128` (Intel QSV / AMD VA-API) or NVIDIA NVENC and set `/System/Configuration/encoding` automatically.

Step 7: Wire Seerr -> Jellyfin, Radarr & Sonarr
  - Initialize Seerr via `/api/v1/settings/jellyfin`, `/api/v1/settings/radarr`, `/api/v1/settings/sonarr`.
```

### Honest Guided VPN Wizard
- Displays an unbiased WireGuard feature table: **Proton VPN** *(WireGuard + NAT-PMP port forwarding)*, **AirVPN** *(WireGuard + static port forwarding)*, **Mullvad** *(WireGuard, no port forwarding)*, or **Custom WireGuard `.conf`**.
- User uploads `wg0.conf` → saved `0600` to `/mnt/solar/appdata/gluetun/wg0.conf` → `solar-hub` restarts `gluetun` and displays a live green badge (*"Kill-Switch Verified: External IP hidden"*).

---

## 3. Custom Media UI (`web/media-ui/`) & Rip Cleaner (`internal/ripcleaner/`)

### Custom Media UI (Over Stock Jellyfin REST API)
- **Day-1 Instant Option:** Ship `fladder` immediately in Phase 0/1.
- **Native Solar Media UI (Phase 2):** Built in SvelteKit (`web/media-ui/`) talking directly to Jellyfin's open REST API (zero custom transcoder required):
  - Auth: `POST /Users/AuthenticateByName` (or auto-SSO via Pocket ID / SolarOS session)
  - Home Screen: Full-bleed hero backdrop (`/Items?SortBy=Random&IncludeItemTypes=Movie,Series`), Continue Watching (`/Users/{id}/Items/Resume`), Next Up (`/Shows/NextUp`), Recently Added (`/Users/{id}/Items/Latest`)
  - Playback: Direct Play detection + HLS adaptive stream (`/Videos/{id}/master.m3u8`) via `hls.js`, audio/subtitle track selector, Skip Intro/Credits button, progress reporting (`/Sessions/Playing/Progress`).

### Deterministic Local DVD/Blu-ray Rip Cleaner (`internal/ripcleaner/`)
Watches `/mnt/solar/data/media/rips-inbox/` (works standalone or fed by **Automatic Ripping Machine**):
1. Runs `ffprobe -v quiet -print_format json -show_format -show_streams <file>` to extract true resolution (`1080p`/`2160p`), HDR, codec, audio channels, and duration.
2. Strips polluted tokens via deterministic sanitizer (release-group suffixes, store/Amazon/WEB-DL tags, stray bracket junk) and optionally scrubs dirty embedded tags (`title`, `comment`, `encoder`) with `mkvpropedit --edit info --delete title` while preserving chapters & subtitles.
3. Queries TMDB/TVDB by cleaned title + year + runtime similarity:
   - Confidence `>= 0.95` → moves cleanly to `/data/media/movies/Title (Year)/Title (Year) [1080p].mkv` and triggers Jellyfin `/Library/Refresh`.
   - Confidence `< 0.95` → holds in a **1-Click Before → After Approval Card** in Command Deck so personal rips are never misnamed silently.

---

## 4. "Solar Anywhere" — 1-Click Cloudflare Tunnels & Self-Hosted Pangolin Relay (`internal/ingress/`)

Two built-in zero-port-forward remote access modes (zero artificial 25–100 Mbps speed paywalls):

### Mode A — 1-Click Cloudflare Tunnel (100% Free, Zero VPS)
Using the official Cloudflare v4 REST API (`https://api.cloudflare.com/client/v4`):
1. User pastes a scoped Cloudflare API Token (`Zone:Read`, `DNS:Edit`, `Cloudflare Tunnel:Edit`, optional `Access:Edit` & `Firewall:Edit`).
2. `solar-hub` calls:
   - `POST /accounts/{account_id}/cfd_tunnel` → creates `solaros-<cluster>` remotely-managed tunnel and fetches its token (`GET .../token`).
   - Launches managed `cloudflare/cloudflared:latest` container on the Hub.
3. On each per-app **"Expose on Domain"** toggle:
   - `PUT /accounts/{account_id}/cfd_tunnel/{tunnel_id}/configurations` → updates ingress rule (`photos.yourdomain.com → http://<target-node-ip>:<port>`).
   - `POST /zones/{zone_id}/dns_records` → creates proxied `CNAME` (`photos → <tunnel_id>.cfargotunnel.com`).
   - Optional 1-click **Country GeoIP WAF Rule** + **Cloudflare Access PIN/Email OTP Policy**.
4. **Automatic Gotcha Protections:**
   - Local **AdGuard Home Split-DNS** rewrites `*.yourdomain.com → <hub-lan-ip>` when home (full gigabit LAN speed, bypasses Cloudflare!).
   - **Immich** auto-configures `<95 MB` chunked uploads to avoid Cloudflare's 100 MB request cap.

### Mode B — Self-Hosted "Solar Relay" (100% HexOS Anywhere Parity, Uncapped Speed)
1-click provisioner deploys **Pangolin + WireGuard + Caddy + CrowdSec** onto any \$0–\$4/mo VPS (Oracle Always Free, Hetzner, RackNerd):
- **Masked Home IP + Zero Port Forwarding + Uncapped 1 Gbps+ throughput.**
- **Default 6-Digit PIN / Pocket ID Passkey Auth Gate** + CrowdSec brute-force bans.
- **Relay-Edge Country GeoIP Blocking** (dropped before reaching your home network).
- **Smart TV / Console Device Approval Flow:**
  1. Headless client (Apple TV, Roku, Jellyfin TV app) hits `watch.yourdomain.com` without a browser auth cookie.
  2. Relay middleware intercepts and creates a `pending` row in `approved_devices` + pushes a WebSocket alert to SolarOS Command Deck (*"New Device Waiting: Apple TV from 203.0.113.5 — [Approve] / [Block]"*).
  3. Clicking **Approve** issues a signed device token/IP allowlist rule immediately—zero VPN app needed on the TV!
- **Raw TCP/UDP Game Server Forwarding:** Exposes `mc.yourdomain.com:25565`, `palworld.yourdomain.com:8211`, etc. through the encrypted WireGuard tunnel with masked home IP & DDoS shielding.

---

## 5. Game Servers + 1-Click Mod Manager (`internal/arcade/`)

Declarative **Pelican / Calagopus-style YAML blueprints** (`catalog/games/<game>.yaml`) cover 20+ titles:
- **Lineup:** Minecraft (Java: Vanilla/Paper/Purpur/Fabric/Forge/NeoForge + Bedrock), Satisfactory, Rust, Palworld, Valheim, Sons of the Forest, Enshrouded, Project Zomboid, Hytale, CS2, CoD4x, Left 4 Dead 2, 7 Days to Die, ARK, Terraria & `tModLoader`, Factorio, V Rising, Stardew Valley, Subnautica (Nitrox), and RomM.
- **Mod Manager Pipeline:**
  1. Query **Modrinth API v2** (`GET https://api.modrinth.com/v2/search`, `GET /v2/project/{id}/version?loaders=["fabric"]&game_versions=["1.21.4"]`), **CurseForge API**, or **SteamCMD Workshop**.
  2. Resolve required dependency mods automatically.
  3. Take instant pre-mod ZFS snapshot: `zfs snapshot tank/gameservers/<id>@pre-mod-<timestamp>`.
  4. Download `.jar`/mod files into server `mods/` folder, restart container, stream live console logs via WebSocket; 1-click **"Undo Mod Change"** rolls back the ZFS snapshot instantly!

---

## 6. Incus "Install Any VM" Engine & 1-Click Dynamic GPU Passthrough (`internal/vms/`)

### Two-Tier VM Deployment (via Incus REST API `/1.0/instances`)
1. **Tier 1 — Curated 1-Click Profiles (`catalog/vms/*.yaml`):** Bazzite, CachyOS, Fedora, Linux Mint, Ubuntu, Debian, Arch, Home Assistant OS, Windows 11 (automated `cloud-init` / Kickstart / Preseed / `autounattend.xml` + slipstreamed VirtIO drivers + QEMU guest agent).
2. **Tier 2 — Bring Any OS / ISO:** Paste any `.iso` URL, upload any `.iso`, or browse the live Incus Community Image Server (`images.linuxcontainers.org`). Auto-detects Windows vs. Linux → automatically enables UEFI Secure Boot + virtual TPM 2.0 for Windows 11, VirtIO-SCSI storage, and opens an instant in-browser SPICE/noVNC console.

### 1-Click Dynamic GPU & PCIe Passthrough Algorithm (No GRUB/Hex Editing!)
1. **Install-Time Prep:** `installer/bootstrap.sh` automatically appends `intel_iommu=on` (or `amd_iommu=on`) + `iommu=pt` to `/etc/default/grub` and loads `vfio_pci`—showing clear BIOS instructions if VT-d/AMD-Vi is disabled.
2. **Human-Readable Hardware Discovery (`GET /api/v1/nodes/{id}/pci`):**
   - Walk `/sys/kernel/iommu_groups/<group>/devices/<pci_addr>`.
   - Group each GPU (`class 0x030000`/`0x030200`) automatically with sibling HDMI Audio (`0x040300`) and USB-C controllers in the same slot/IOMMU group.
   - Run **4-Point Safety Guardrail**:
     1. IOMMU enabled?
     2. Host keeps another GPU (iGPU or secondary card) unless user confirms headless override?
     3. Does the IOMMU group contain ONLY GPU + companion audio/USB (NO storage HBA, NVMe, or primary NIC)? If unsafe → refuse handoff with exact explanation!
3. **Dynamic Shared-Container ↔ Dedicated-VM Switch (`POST /api/v1/vms/{id}/gpu`):**
   - Gracefully stop any Docker containers currently holding that GPU (e.g., Ollama / Jellyfin / Wolf on the AI PC).
   - Unbind host driver cleanly via sysfs:
     ```bash
     echo "<pci_addr>" > /sys/bus/pci/devices/<pci_addr>/driver/unbind
     echo "vfio-pci"   > /sys/bus/pci/devices/<pci_addr>/driver_override
     echo "<pci_addr>" > /sys/bus/pci/drivers_probe
     ```
   - Attach GPU + companion audio PCI devices to the Incus VM (`type: gpu` / `type: pci`), apply automatic anti-Error-43 & AMD reset-bug settings, and boot the VM (optional **Sunshine + Moonlight** auto-install for Bazzite/Windows!).
   - **Auto-Reclaim on VM Stop:** When the VM shuts down, unbind `vfio-pci`, clear `driver_override`, rebind `nvidia`/`amdgpu`, and restart Ollama/Jellyfin/Wolf automatically!
   - Also supports 1-click **Full USB Controller Passthrough** for plugging physical monitor/keyboard/mouse straight into the VM.

---

## 7. Encrypted Buddy Backup & Non-Destructive Restore (`internal/backup/`)

- **Zero-Knowledge Encryption by Default:** Client-side AES-256-GCM encryption (`restic` with repository password or native ZFS encrypted `zfs send -w` raw streams) *before* leaving the Hub. Neither buddy can read the other's data even with root access.
- **Zero-Port-Forward Peer Mesh:** Mutual WireGuard/Tailscale pairing via 1-time invite code; strict disk quotas enforced at the ZFS layer (`zfs set quota=<N>G tank/backups/buddy-vault/<peer_id>`).
- **Bandwidth Modes:** `full`, `smart` (auto-throttles via `restic --limit-upload` or `tc` whenever active Jellyfin/Wolf/game traffic is detected), or `custom` Mbps.
- **Non-Destructive Single-Folder Restore:** Always extracts to `<target_path> (Restored YYYY-MM-DD_HHMM)`—**never overwrites live folders!**
- **Whole-Server Disaster Recovery:** Printable/downloadable **Emergency Recovery Kit** bundles your recovery key + latest `solar-seed.enc`. Boot SolarOS on replacement hardware → link to your buddy → enter recovery key → restores ZFS datasets, apps, game worlds, and files automatically.
