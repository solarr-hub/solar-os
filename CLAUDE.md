# CLAUDE.md — SolarOS Master Engineering & Agent Handoff Guide

> **Purpose:** This file equips any AI coding agent (Claude Code, Antigravity, Cursor) or human engineer to open `solar-os` cold and build the entire platform cleanly from Phase 0 to v1.0 without guessing architecture, schemas, APIs, security boundaries, or scope.

---

## 1. Project Identity & Mission

- **Name:** **SolarOS** (`github.com/solarr-hub/solar-os`)
- **License:** MIT (100% free & open source forever — zero paywalls, zero drive caps, zero enterprise nag popups)
- **What It Is:** A local-first, reformat-proof **Home Server, Multi-Device Cluster & Local AI NAS Control Plane** built on **TrueNAS SCALE (24.10+ / 25.04+ official WebSocket API for ZFS, SMB/Time Machine, Docker Compose, Incus VMs, SMART & OS updates)** plus our lightweight **`solar-agent`** for clustering your AI PC and laptops under one **HexOS × Proxmox hybrid dashboard**.
- **Explicit Non-Goals:**
  - **NO Proxmox VE dependency** as the storage hub (use TrueNAS SCALE for storage/ZFS/Docker/Incus + `solar-agent` for multi-node clustering without 3-node Corosync quorum fragility).
  - **NO custom Linux kernel or filesystem** (TrueNAS SCALE handles OpenZFS, SMB ACLs, and atomic OS updates).
  - **NO baking apps into `solar-hub`:** Standalone apps we build (such as the custom Jellyfin client in `apps/media-client/`) MUST live as independent containerized apps, never mixed into the OS dashboard binary.
  - **NO fake/mock data or marketing slogans in the OS UI:** Never show hardcoded fake disks/GPUs, "100% Free" cards, or "Simulate/Demo" buttons in the Command Deck.
  - **NO preloaded piracy sites, trackers, or copyrighted links** (clean open-source container orchestration only).

---

## 2. Source-of-Truth Documentation Map

Read these five specs in order before making architectural changes:

| File | Scope & Implementation Details |
| :--- | :--- |
| [`docs/01_vision_and_competitive_analysis.md`](./docs/01_vision_and_competitive_analysis.md) | Vision, competitive positioning vs. HexOS/Proxmox/Unraid/TrueNAS/Zettlab/UGREEN, non-functional requirements, RAM/latency budgets, UI design system tokens. |
| [`docs/02_base_os_and_system_architecture.md`](./docs/02_base_os_and_system_architecture.md) | Pure Debian + Incus + ZFS + Docker topology, **complete SQLite schema**, **complete Hub/Agent REST & WebSocket API contracts**, Drive Certification & SAS 520→512 fix, **20-point Health Diagnostic thresholds**, ZFS-safe Update Engine, **Solar Seed** encryption/restore spec, and Unattended ISO pipeline. |
| [`docs/03_app_catalog_media_vm_and_backups.md`](./docs/03_app_catalog_media_vm_and_backups.md) | 3-Tier App Catalog **YAML manifest schema**, exact **`*arr`/Jellyfin/qBittorrent/Gluetun API cross-wiring playbook**, Custom Media UI Jellyfin API map, Rip Cleaner rules, **1-Click Cloudflare Tunnel v4 API & Solar Relay (Pangolin) + Smart TV Device Approval**, Moddable Game Servers (Modrinth/CurseForge), **Incus Any-VM & Dynamic IOMMU/VFIO 1-Click GPU Passthrough algorithm**, and **Non-Destructive Encrypted Buddy Backup protocol**. |
| [`docs/04_local_ai_nas_engine.md`](./docs/04_local_ai_nas_engine.md) | Cluster-native Local AI NAS engine: FastAPI + Qdrant/`sqlite-vec` + FTS5 schema, **Reciprocal Rank Fusion (RRF)** hybrid search, model roster by VRAM tier, Immich federation, transparent **Force Re-Index / Retry Failed** queue, and **HIVE** LAN GPU offload batch-leasing protocol. |
| [`docs/05_anti_graveyard_roadmap_and_mvp.md`](./docs/05_anti_graveyard_roadmap_and_mvp.md) | **Strict Phase-Gated Ticket Backlog (`P0-01` → `P4-08`)** with exact target file paths, acceptance criteria, and quiet 2-VM local test workflow. |

---

## 3. Tech Stack & Directory Conventions

| Layer | Technology | Target Paths |
| :--- | :--- | :--- |
| **Control Plane Hub & Worker Agent** | **Go 1.23+** (minimal deps, static Linux binaries `CGO_ENABLED=0` where possible; `modernc.org/sqlite` for pure-Go SQLite!) | `cmd/solar-hub/`, `cmd/solar-agent/`, `internal/*` |
| **Web UIs (Command Deck + Standalone Media App)** | Embedded Command Deck UI (`cmd/solar-hub/ui/`) + Independent Jellyfin App (`apps/media-client/`) | `cmd/solar-hub/ui/`, `apps/media-client/` |
| **App, Stack, Game & VM Blueprints** | **Declarative YAML + Docker Compose v2** | `catalog/stacks/`, `catalog/apps/` |
| **Local AI Indexer & HIVE Worker** | **Python 3.12+ (SQLite FTS5 + vector RRF; multimodal upgrade queued)** | `ai-engine/indexer/`, `ai-engine/hive-worker/` |
| **Bootable TrueNAS SCALE ISO Remaster** | **TrueNAS SCALE 25.04.2.6 + `xorriso` replay + `/data/solaros` POSTINIT** | `installer/build-iso.sh`, `installer/truenas/` |

### Pure-Go / Static Binary Rule
- Prefer **pure-Go packages** (e.g., `modernc.org/sqlite` instead of `mattn/go-sqlite3`) so `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build` and `GOARCH=arm64` cross-compile effortlessly in GitHub Actions without C toolchains.
- All shell scripts (`*.sh`) MUST use **Unix LF line endings** (enforced by `.gitattributes`).

---

## 4. Non-Negotiable Safety & Security Invariants

Any code PR or agent change MUST uphold all 8 invariants:

1. **Never Auto-Wipe a Disk Without Explicit Confirmation:** Storage creation and ISO installs must highlight disk model, serial, size, and existing partitions—and require explicit user confirmation before formatting.
2. **Never Overwrite Live Data on Backup Restore:** Buddy Backup & ZFS folder restores MUST always restore into a new timestamped directory (`<folder> (Restored YYYY-MM-DD_HHMM)`).
3. **Admin & `*arr` Apps Private by Default:** `solar-hub`, `qbittorrent`, `qui`, `prowlarr`, `radarr`, `sonarr`, `lidarr`, `bazarr`, `profilarr` MUST default to `expose_public: false` (LAN / Tailscale-only). Public exposure requires explicit user opt-in + PIN/Passkey/Cloudflare Access gate.
4. **VPN Kill-Switch Enforcement:** Any download container configured with VPN (`qbittorrent`) MUST bind exclusively via `network_mode: "service:gluetun"`—never publish torrent client ports directly on the host bridge outside Gluetun.
5. **Atomic Pre-Update Snapshots:** Every app upgrade or game-server mod change MUST take a ZFS dataset snapshot (or tar backup fallback on non-ZFS test VMs) *before* modifying files/images and auto-rollback if the 60s healthcheck fails.
6. **ZFS-Safe OS Kernel Updates:** Never reboot into a newly installed Debian kernel unless `zfs` module build/availability for that target kernel version has been verified.
7. **IOMMU Group Isolation Before GPU Passthrough:** Refuse PCIe/GPU VM handoff if the device shares an IOMMU group with a host storage controller, boot NVMe, or primary management NIC, or if passing the GPU leaves the host headless without an explicit headless override.
8. **Zero Secrets in Git:** Never commit `.env`, `wg0.conf`, Cloudflare tokens, `solar-seed.yaml`, or `cluster-state.json`. All runtime secrets live under `/var/lib/solaros/` (`0600` permissions) or encrypted `solar-seed.enc`.

---

## 5. Build, Test & CI Verification Commands

Run before every commit:

```bash
# Go unit tests with race detector
go test -v -race ./...

# Cross-compile Linux Hub & Agent binaries
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o dist/solar-hub-linux-amd64 ./cmd/solar-hub
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o dist/solar-agent-linux-amd64 ./cmd/solar-agent

# Validate bash scripts (LF endings required!)
bash -n installer/bootstrap.sh

# Validate media stack Docker Compose syntax
(cd catalog/stacks/media-suite && cp -n .env.example .env && docker compose config -q)

# When web/command-deck exists (Phase 1+):
(cd web/command-deck && npm ci && npm run check && npm run build)

# When ai-engine/ exists (Phase 4+):
(cd ai-engine/indexer && pytest -q)
```

---

## 6. How to Pick Up Work Right Now

1. Open [`docs/05_anti_graveyard_roadmap_and_mvp.md`](./docs/05_anti_graveyard_roadmap_and_mvp.md) and locate the **first unchecked ticket** (`[ ]`).
2. **Respect Phase Gates:** Do not implement Phase *N+1* tickets until all Phase *N* tickets are checked `[x]` and their acceptance criteria pass CI.
3. **Current Honest Status (Vertical-Slice Build Plan):**
   - `[x]` **Core Go Packages & Unit Tests:** `internal/{truenas,tasks,telemetry,db,cluster,apps,arcade,backup,health,ingress,ripcleaner,seed,storage,updates,vms}` all compile and pass `go test -race ./...`.
   - `[x]` **Step 1 (TrueNAS SCALE ISO & Async Jobs):** TrueNAS SCALE 25.04.2.6 hybrid BIOS+UEFI ISO builder (`installer/build-iso.sh`, `installer/truenas/`), automatic first-boot `midclt` local API key bootstrap (`/data/solaros/truenas-bootstrap.json`), and real TrueNAS async job polling (`core.get_jobs` in `internal/truenas/client.go`).
   - `[ ]` **NEXT UP — Step 1 Live Verification:** Boot `solaros-amd64.iso` inside a Proxmox VM, verify zero-config TrueNAS auto-bootstrap and live TrueNAS RPCs over LAN.
   - `[ ]` **Slice 2:** Real authentication/sessions + first-boot wizard + live-hardened ZFS pool/dataset/SMB/SAS-520B management against real TrueNAS middleware.
   - `[ ]` **Slice 3:** Real WireGuard `wg0.conf` upload + Full Media Stack deployment + live API cross-wiring against running containers.
   - `[ ]` **Slice 4:** Real Arcade Modrinth `.jar` installation + ZFS world snapshots + live WebSocket container console/logs.
   - `[ ]` **Slice 5:** Real multimodal Local AI NAS (`pypdf`, `RapidOCR`, `SigLIP`/`OpenCLIP`, `ffmpeg` keyframes, Immich federation, Ollama RAG).
   - `[ ]` **Slice 6:** Real Incus VMs + in-browser noVNC console + GPU passthrough + real WireGuard/Restic Buddy Backup daemon + UI polish + syncing `docs/02`–`05` to TrueNAS SCALE.
4. Update the checklist in `docs/05_anti_graveyard_roadmap_and_mvp.md` and Section 6 of `CLAUDE.md` at the end of every completed milestone!
