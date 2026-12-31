# 02 — Base OS, Multi-Node Clustering, Storage, Diagnostics & Updates (Technical Spec)

> **Locked-In Base OS:** **Pure Debian 12/13 (Bookworm/Trixie) + OpenZFS + Incus (KVM/LXC) + Docker Engine (Compose v2) + WireGuard/Tailscale Mesh** — *zero Proxmox VE dependency.*

---

## 1. System Topology ("The Solar System" Hub-and-Spoke Mesh)

Unlike Proxmox VE (which requires 3+ always-on nodes for Corosync quorum and breaks when a laptop or AI PC sleeps), SolarOS uses a **resilient Hub-and-Spoke + Encrypted Mesh** topology:

```mermaid
flowchart TD
    Browser["Browser / Phone / TV (http://solar.local or https://solar.yourdomain.com)"] --> UI["Embedded SvelteKit Command Deck UI"]
    UI --> Hub["solar-hub Daemon (Go Single Binary :7070, SQLite WAL)"]

    subgraph HubHost["Primary Storage Hub (e.g. Dell PowerEdge — Always On)"]
        Hub --> StorageSvc["internal/storage (ZFS / FlexPool / SMART / SAS / SMB / NFS)"]
        Hub --> AppSvc["internal/apps (Docker Engine SDK + Auto-Wire + ZFS Snapshots)"]
        Hub --> IngressSvc["internal/ingress (Cloudflare API + cloudflared + Pangolin + Caddy)"]
        Hub --> HealthSvc["internal/health (20-Point Diagnostics + Deep Check + IPMI + NUT)"]
        Hub --> SeedSvc["internal/seed (AES-256-GCM Solar Seed Export & Restore)"]
        Hub --> BackupSvc["internal/backup (Encrypted Buddy Backup + Non-Destructive Restore)"]
    end

    Hub <-->|WireGuard / Tailscale Mesh + Authenticated HTTPS/WS| AgentAI["solar-agent on AI PC (Role: ai-compute)"]
    Hub <-->|Encrypted Mesh| AgentEdge["solar-agent on Laptop / Mini-PC (Role: edge)"]

    subgraph AINode["AI Compute Node (May Sleep/Wake Freely)"]
        AgentAI --> DockerAI["Docker GPU Workloads (Ollama, Open WebUI, Wolf, Heavy Game Servers)"]
        AgentAI --> IncusAI["Incus KVM VMs + Dynamic VFIO GPU Passthrough (Bazzite, Windows)"]
        AgentAI --> HiveAI["Solar HIVE AI Worker (High-Speed Embeddings / OCR / Whisper)"]
    end
```

### Node Lifecycle & Liveness State Machine
- Agents send `POST /api/v1/cluster/heartbeat` every `10s`.
- Derived status computed dynamically from `now - last_seen`:
  - `<= 30s` → **`online`** (eligible for immediate workload dispatch)
  - `31s .. 5m` → **`sleeping`** (graceful standby; Hub falls back to local low-priority queue for AI indexing, never triggers error alarms)
  - `> 5m` → **`offline`** (optional alert if node is marked `always_on: true`, silent if `sleep_capable: true`)
- **Remote Command Execution:** Hub dispatches tasks (deploy stack, create VM, bind GPU, run health check, update agent) to workers over authenticated **mTLS / Bearer-key HTTP+WebSocket** channels over LAN or WireGuard mesh—never raw password SSH.

---

## 2. Core SQLite Database Schema (`internal/db/migrations/001_init.sql`)

All Hub state lives in a single pure-Go SQLite database (`/var/lib/solaros/solar.db`, `PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;`):

```sql
CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  username TEXT UNIQUE NOT NULL,
  password_hash TEXT NOT NULL,           -- Argon2id
  role TEXT NOT NULL DEFAULT 'admin',    -- admin | member
  pocket_id_sub TEXT,                    -- Optional OIDC Passkey subject
  created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS nodes (
  id TEXT PRIMARY KEY,                   -- 'hub-local' or 'node-<hex>'
  hostname TEXT NOT NULL,
  role TEXT NOT NULL,                    -- storage-hub | ai-compute | compute | edge
  address TEXT NOT NULL,
  mesh_ip TEXT,                          -- WireGuard / Tailscale IP
  auth_key_hash TEXT NOT NULL,           -- SHA-256 of bearer secret
  sleep_capable BOOLEAN NOT NULL DEFAULT 0,
  agent_version TEXT NOT NULL DEFAULT '',
  hardware_json TEXT NOT NULL DEFAULT '{}', -- HardwareStats JSON
  joined_at DATETIME NOT NULL,
  last_seen DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS join_tokens (
  token TEXT PRIMARY KEY,                -- 'SOLAR-XXXX-XXXX'
  expires_at DATETIME NOT NULL,
  used_at DATETIME,
  used_by_node_id TEXT
);

CREATE TABLE IF NOT EXISTS storage_pools (
  id TEXT PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id),
  name TEXT NOT NULL,                    -- e.g. 'tank'
  pool_type TEXT NOT NULL,               -- zfs-single | zfs-mirror | zfs-raidz1 | zfs-raidz2 | flexpool
  mount_path TEXT NOT NULL,              -- '/mnt/solar'
  devices_json TEXT NOT NULL,            -- JSON array of /dev/disk/by-id/...
  status TEXT NOT NULL,                  -- healthy | degraded | scrubbing | offline
  total_bytes INTEGER NOT NULL DEFAULT 0,
  used_bytes INTEGER NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS shares (
  id TEXT PRIMARY KEY,
  pool_id TEXT NOT NULL REFERENCES storage_pools(id),
  name TEXT NOT NULL,                    -- e.g. 'media', 'documents', 'photos'
  rel_path TEXT NOT NULL,
  visibility TEXT NOT NULL,              -- public | private
  access_json TEXT NOT NULL DEFAULT '{}', -- per-user ro/rw map
  smb_enabled BOOLEAN NOT NULL DEFAULT 1,
  nfs_enabled BOOLEAN NOT NULL DEFAULT 0,
  timemachine_enabled BOOLEAN NOT NULL DEFAULT 0,
  ai_index_enabled BOOLEAN NOT NULL DEFAULT 0,
  created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS installed_stacks (
  id TEXT PRIMARY KEY,
  catalog_id TEXT NOT NULL,              -- e.g. 'media-suite'
  node_id TEXT NOT NULL REFERENCES nodes(id),
  schema_version INTEGER NOT NULL,
  app_version TEXT NOT NULL,
  config_json TEXT NOT NULL,             -- non-secret config overrides
  status TEXT NOT NULL,                  -- deploying | running | degraded | stopped | rolling_back
  last_snapshot TEXT,                    -- ZFS snapshot name before last update
  updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS ingress_routes (
  id TEXT PRIMARY KEY,
  app_name TEXT NOT NULL,
  node_id TEXT NOT NULL REFERENCES nodes(id),
  target_url TEXT NOT NULL,              -- e.g. 'http://10.88.0.2:8096'
  subdomain TEXT NOT NULL,               -- e.g. 'watch'
  domain TEXT NOT NULL,                  -- e.g. 'yourdomain.com'
  mode TEXT NOT NULL,                    -- lan-only | cloudflare-tunnel | solar-relay | tailscale
  auth_mode TEXT NOT NULL DEFAULT 'pin', -- none | pin | passkey | cloudflare-access
  pin_hash TEXT,
  allowed_countries_json TEXT NOT NULL DEFAULT '["US"]',
  protocol TEXT NOT NULL DEFAULT 'http', -- http | tcp | udp (games)
  enabled BOOLEAN NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS approved_devices (
  id TEXT PRIMARY KEY,
  route_id TEXT NOT NULL REFERENCES ingress_routes(id),
  device_fingerprint TEXT NOT NULL,
  label TEXT NOT NULL,                   -- e.g. 'Living Room Apple TV'
  client_ip TEXT NOT NULL,
  status TEXT NOT NULL,                  -- pending | approved | blocked
  created_at DATETIME NOT NULL,
  approved_at DATETIME
);

CREATE TABLE IF NOT EXISTS vms (
  id TEXT PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id),
  name TEXT NOT NULL,
  template_id TEXT,                      -- 'bazzite' | 'cachyos' | 'fedora' | 'custom-iso'
  cpu_cores INTEGER NOT NULL,
  memory_mb INTEGER NOT NULL,
  disk_gb INTEGER NOT NULL,
  gpu_pci_addr TEXT,                     -- optional assigned GPU PCI address
  usb_controller_pci TEXT,
  status TEXT NOT NULL,
  created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS buddy_peers (
  id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL,
  mesh_endpoint TEXT NOT NULL,
  public_key TEXT NOT NULL,
  quota_given_gb INTEGER NOT NULL,
  quota_received_gb INTEGER NOT NULL,
  bandwidth_mode TEXT NOT NULL DEFAULT 'smart', -- full | smart | custom
  bandwidth_mbps INTEGER,
  last_sync_at DATETIME,
  status TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS diagnostic_runs (
  id TEXT PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id),
  started_at DATETIME NOT NULL,
  finished_at DATETIME,
  overall_status TEXT NOT NULL,          -- pass | warn | fail
  checks_json TEXT NOT NULL              -- array of 20+ DiagnosticCheck results
);

CREATE TABLE IF NOT EXISTS audit_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  target TEXT NOT NULL,
  details_json TEXT,
  created_at DATETIME NOT NULL
);
```

---

## 3. Hub REST & WebSocket API Contract (`/api/v1/...`)

All non-public endpoints require a session cookie / JWT (or Node Bearer key for `/cluster/heartbeat` & `/cluster/tasks`).

| Domain | Endpoint | Purpose |
| :--- | :--- | :--- |
| **Health** | `GET /health` | Unauthenticated liveness probe (`version`, `uptime`). |
| **Cluster** | `GET /api/v1/cluster/nodes` | List all nodes + live CPU/RAM/GPU/Disk telemetry + status. |
| | `POST /api/v1/cluster/tokens` | Mint single-use `SOLAR-XXXX-XXXX` pairing token (15m TTL). |
| | `POST /api/v1/cluster/join` | Register new worker node using pairing token → returns `{node_id, auth_key}`. |
| | `POST /api/v1/cluster/heartbeat` | Worker heartbeat with fresh `HardwareStats`. |
| **Storage** | `GET /api/v1/nodes/{id}/disks` | Run `lsblk` + `smartctl -j` + SMR/520B-SAS check across all drives. |
| | `POST /api/v1/nodes/{id}/disks/{dev}/certify` | Start background Drive Certification (SMART + surface/SMR check). |
| | `POST /api/v1/nodes/{id}/disks/{dev}/format-512` | Reformat 520-byte T10-PI enterprise SAS drive to 512-byte (`sg_format`). |
| | `POST /api/v1/storage/pools` | Create ZFS (`single`/`mirror`/`raidz1`/`raidz2`) or FlexPool (`MergerFS+SnapRAID`). |
| | `POST /api/v1/storage/pools/{id}/expand` | Trigger OpenZFS 2.3+ RAIDZ single-drive expansion (`zpool attach`). |
| | `POST /api/v1/storage/pools/{id}/deep-check` | Trigger simultaneous background SMART self-test + ZFS scrub. |
| | `GET/POST /api/v1/storage/shares` | Manage Public/Private SMB, NFS, Time Machine, and AI-Index toggles. |
| **Apps & Stacks** | `GET /api/v1/catalog` | Return Tier 1 Stacks + Tier 2 YAML Apps + Game Server blueprints. |
| | `POST /api/v1/stacks/deploy` | Deploy stack (or custom Compose) onto target node + run API auto-wirer. |
| | `POST /api/v1/stacks/{id}/update` | ZFS snapshot → schema migrate → pull → 60s healthcheck → auto-rollback on fail. |
| | `POST /api/v1/vpn/verify` | Upload WireGuard `.conf` → deploy Gluetun → run external IP-leak check. |
| **Ingress / Anywhere** | `POST /api/v1/ingress/cloudflare/connect` | Validate API token → auto-create managed tunnel & launch `cloudflared`. |
| | `POST /api/v1/ingress/relay/provision` | Auto-provision self-hosted Pangolin + WireGuard + CrowdSec on user VPS. |
| | `PUT /api/v1/ingress/routes/{app}` | Toggle exposure, subdomain, PIN/Passkey gate, country GeoIP allowlist. |
| | `GET/POST /api/v1/ingress/devices` | Approve or block waiting Smart TVs / consoles / headless clients. |
| **VMs & GPU** | `GET /api/v1/nodes/{id}/pci` | List human-readable GPU+Audio & USB cards with IOMMU isolation status. |
| | `POST /api/v1/vms` | Deploy curated VM (Bazzite/CachyOS/Fedora/Mint/Win11) or custom ISO URL/upload. |
| | `POST /api/v1/vms/{id}/gpu` | Dynamically switch GPU from Shared Container Mode → Dedicated VM VFIO (and back). |
| | `WS /api/v1/vms/{id}/console` | WebSocket SPICE/noVNC proxy for in-browser VM display. |
| **Diagnostics** | `POST /api/v1/nodes/{id}/diagnostics/run` | Start 1-minute 20+ check diagnostic suite (persists report even if browser closes). |
| | `GET /api/v1/nodes/{id}/hardware/live` | Real-time sensors (CPU/GPU/NVMe/HDD temps, fans, ECC EDAC, UPS, NIC). |
| **Updates & Seed** | `GET /api/v1/updates` / `POST /api/v1/updates/apply` | Check/apply ZFS-safe OS, rolling Cluster Agent, and CI-verified App updates. |
| | `POST /api/v1/seed/export` / `POST /api/v1/seed/restore` | Export or restore encrypted `solar-seed.enc` (AES-256-GCM + Argon2id). |
| **Live Events** | `WS /api/v1/events` | Stream job progress bars, container logs, diagnostic progress, and device approval alerts. |

---

## 4. Storage Engine, Drive Certification & Enterprise SAS Auto-Fix (`internal/storage`)

### Smart Pool Topology Recommendation Algorithm
```text
Inputs: list of unused non-boot disks D (sorted by size)
1. Pre-check each disk:
   - Query `smartctl -j -a <dev>`: flag reallocated_sectors > 0, pending_sectors > 0, or NVMe pct_used > 90%.
   - Check sector size (`blockdev --getss` / `sg_readcap`): if 520 bytes or T10-PI DIF enabled -> mark `needs_512_reformat = true`, offer 1-click `sg_format --format --size=512 --fmtpinfo=0`.
   - Check model against embedded SMR drive database -> warn clearly before adding to ZFS RAIDZ!
2. Recommend layout:
   - len(D) == 1               -> zfs-single (expandable to mirror later)
   - len(D) == 2 & sizes ~eq   -> zfs-mirror (RAID 1, 1 drive fault tolerance)
   - len(D) 3..5 & sizes ~eq   -> zfs-raidz1 (1 drive fault tolerance, ashift=12, compression=lz4, atime=off)
   - len(D) >= 6 & sizes ~eq   -> zfs-raidz2 (2 drive fault tolerance)
   - Mixed drive sizes (>15% variance) -> FlexPool (MergerFS + SnapRAID with largest drive as parity)
```

### Unified Atomic Hardlink Directory Standard (`/mnt/solar`, UID/GID `1000:1000`)
Every app mounts `/mnt/solar/data:/data` so moves from `downloads/complete` → `media/movies` are instant hardlinks (zero double disk writes):
```text
/mnt/solar/
├── data/
│   ├── media/{movies,tv,music,youtube,rips-inbox}/
│   └── downloads/{complete,incomplete}/
├── photos/          # Immich ZFS dataset
├── documents/       # Personal PDFs/scans (SMB + AI indexed)
├── appdata/         # One ZFS dataset per app -> <1s pre-update snapshots!
├── gameservers/     # One ZFS dataset per game server -> <1s pre-mod snapshots!
├── vms/             # Incus ZFS storage pool
└── backups/{seeds,buddy-vault}/
```

---

## 5. 20-Point Cluster Hardware Health & Diagnostics Engine (`internal/health`)

Runs on-demand (`~60s`) or nightly across **every online node** (PowerEdge, AI PC, Laptop) and saves persistent reports in `diagnostic_runs`:

| # | Check | Probe Command / Source | Warn Threshold | Fail Threshold |
| :---: | :--- | :--- | :--- | :--- |
| 1 | ZFS Pool Health | `zpool status -x` | `RESILVERING` | `DEGRADED` / `FAULTED` |
| 2 | ZFS Pool Capacity | `zpool list -Hp` | `>= 80%` full | `>= 90%` full |
| 3 | Boot Drive Free Space | `statfs("/")` | `< 15%` free | `< 5%` free |
| 4 | SMART Overall Health | `smartctl -j -H` | Pre-fail warning | `passed == false` |
| 5 | SMART Bad / Pending Sectors | `smartctl -j -A` | `> 0` reallocated | Growing / uncorrectable |
| 6 | NVMe Wear Level | `smartctl -j` (`percentage_used`) | `>= 80%` | `>= 95%` |
| 7 | HDD / NVMe Temperatures | `smartctl` / `hwmon` | HDD `> 48°C` / NVMe `> 70°C` | HDD `> 55°C` / NVMe `> 80°C` |
| 8 | CPU & VRM Temperatures | `sensors -j` / `ipmitool` | `> 80°C` sustained | `> 92°C` / throttling |
| 9 | Chassis Fan Health | `lm-sensors` / Dell iDRAC IPMI | RPM anomaly | Fan `0 RPM` stalled |
| 10 | ECC Memory Errors | `rasdaemon` / `/sys/devices/system/edac` | Correctable `> 0` | Uncorrectable `> 0` |
| 11 | OOM Killer History | `journalctl -k --since -7d` | `>= 1` event | Repeated app kills |
| 12 | GPU Health & Thermals | `nvidia-smi` / AMD `sysfs` / Intel | `> 82°C` | `> 92°C` / Xid errors |
| 13 | UPS Battery & Power | `upsc` (NUT / PeaNUT) | On battery / `< 50%` | `< 20%` (triggers shutdown!) |
| 14 | Network Link & Drops | `/sys/class/net/*/statistics` | Link speed below rated | High RX/TX errors |
| 15 | DNS & Rebind Protection | Local resolver probe (`*.yourdomain.com`) | Split-DNS mismatch | DNS unreachable |
| 16 | System Clock / NTP Sync | `timedatectl show` | Drift `> 500ms` | Unsynced |
| 17 | Docker Daemon & Disk | Docker Engine `/info` | Unused bloat `> 20 GB` | Daemon unhealthy |
| 18 | Incus Daemon & Storage | Incus `/1.0` REST API | Pool warning | Daemon unreachable |
| 19 | VPN Kill-Switch Audit | Gluetun public IP vs host WAN IP | Missing port-forward | IP leak / tunnel down |
| 20 | Hardware Advisory Match | `dmidecode` + `lspci` vs `advisories.json` | Advisory match (e.g., PERC RAID vs IT mode, Ryzen C-states, SMR drive) | Known data-corrupting firmware |

---

## 6. Consistent, 100% Free & Open-Source Update Engine (`internal/updates`)

1. **Debian OS & ZFS-Safe Kernel Gating:** Queries official free Debian apt repos. Before applying any `linux-image-*` update, verifies `zfs-dkms` or prebuilt `zfs-modules` build cleanly for the new kernel version (`dkms status`)—blocking reboot if ZFS is missing so storage pools can never break.
2. **Signed Rolling Cluster Updates (`solar-hub` & `solar-agent`):** Fetches `manifest.json` + SHA-256 signatures from GitHub Releases (`github.com/solarr-hub/solar-os/releases`). Keeps `binary.prev` on disk for 1-click rollback; updates Hub first, then rolls through agents one by one.
3. **CI-Verified App Updates:** GitHub Actions tests manifest image bumps before promoting to `stable`. Hub runs: `zfs snapshot` → schema migration → `docker compose pull && up -d` → 60s HTTP healthcheck → auto-rollback on failure.

---

## 7. Unattended Debian ISO & Encrypted `Solar Seed` Recovery (`installer/`, `internal/seed`)

### Reformat Recovery (`solar-seed.enc`)
- Serializes `nodes`, `storage_pools` (by ZFS pool GUID so existing data pools are **imported untouched**!), `shares`, `installed_stacks` (non-secret configs), `ingress_routes`, `buddy_peers`, and encrypted secrets (Cloudflare token, WireGuard `.conf`, `*arr` keys).
- Encrypted using **Argon2id** key derivation + **AES-256-GCM** into a portable `solar-seed.enc` file (auto-saved to `/mnt/solar/backups/seeds/` and mirrored to Buddy Backup / secondary cluster nodes).

### Blank-PC Debian Installer ISO (`installer/build-iso.sh`)
- Built via Dockerized Debian `live-build` + custom Preseed + minimal 1-screen TUI (`dialog`/`bubbletea`):
  1. Choose **New SolarOS Hub** or **Join Existing Cluster** (enter Hub IP + `SOLAR-XXXX-XXXX` token).
  2. Pick Boot SSD (explicitly highlights smallest SSD and warns if partitions exist).
  3. Unattended Debian install + OpenZFS + Incus + Docker + `solar-hub`/`solar-agent` `systemd` unit (~3–5 min).
  4. Reboot displays `http://solar.local:7070` + QR code → Web Onboarding Wizard (with **"Restore from Solar Seed"** button right on Screen 1!).
