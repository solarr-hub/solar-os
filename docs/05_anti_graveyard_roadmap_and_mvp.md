# 05 — SolarOS Anti-Graveyard Roadmap & Executable Agent Ticket Playbook

> [!WARNING]
> **Strict Phase-Gate Contract (For Both Humans & AI Coding Agents):**  
> Never start a ticket in Phase *N+1* until **every ticket in Phase *N*** is checked `[x]` and its acceptance test passes green in CI and/or on the quiet 2-VM Debian test cluster. New unscheduled ideas go into a `BACKLOG.md` file—never mid-sprint.

---

## 1. Quiet Development & Verification Environment (Zero Midnight Noise)

Build and verify Phases 0–3 completely silently without touching the loud Dell PowerEdge:
- **Test Setup:** Two lightweight Debian 12/13 VMs (VirtualBox, Hyper-V, VMware, or QEMU on Windows, or 1 VM + your quiet laptop):
  - `solar-hub` VM: 2 vCPU, 4 GB RAM, 20 GB boot disk + **two 20 GB virtual data disks** (simulates ZFS Mirror/RAIDZ & drive health!).
  - `solar-worker` VM: 2 vCPU, 2 GB RAM (simulates your AI PC / Laptop joining the cluster, sleeping, and waking!).
- **Production Rollout (Phase 3–4):** Flash the tested SolarOS ISO onto the repaired **Dell PowerEdge**, import your encrypted `solar-seed.enc`, then pair your upcoming **AI PC** + **Laptop** in 30 seconds.

---

## 2. Atomic Ticket Backlog (`P0-01` → `P4-08`)

Any agent opening `solar-os` should locate the **first unchecked `[ ]` ticket**, read its exact target files and spec references, implement it with unit tests, run CI checks, mark it `[x]`, and commit.

### Phase 0 — Quiet 2-VM Cluster, Auto-Wired Media Stack & Solar Seed *(Foundation)*
- [x] **`P0-01` Repo, Docs, `CLAUDE.md` & Green CI**
  - *Files:* `README.md`, `CLAUDE.md`, `LICENSE`, `docs/01..05`, `.github/workflows/ci.yml`
  - *Verified:* `go test -v -race ./...`, `linux/amd64` + `arm64` cross-compile, `bash -n`, `docker compose config -q`.
- [x] **`P0-02` Hub & Worker Agent Cluster Pairing Core**
  - *Files:* `internal/cluster/{types,store,store_test}.go`, `cmd/solar-hub/main.go`, `cmd/solar-agent/main.go`
  - *Verified:* Single-use `SOLAR-XXXX-XXXX` token minting, node registration, live heartbeat status (`online`/`sleeping`/`offline`), JSON persistence, embedded Phase 0 status page.
- [x] **`P0-03` Declarative Full Media Stack & Debian Bootstrapper**
  - *Files:* `catalog/stacks/media-suite/{docker-compose.yml,manifest.yaml,.env.example}`, `installer/bootstrap.sh`, `solar-seed.example.yaml`
  - *Verified:* CI validates Compose syntax (Gluetun kill-switch + qBittorrent + `qui` + Jellyfin + Seerr + full `*arr` + Profilarr + Byparr + Unpackerr + Pinchflat) and bash syntax.
- [ ] **`P0-04` Automatic Media Stack API Cross-Wirer & Solar Seed Engine**
  - *Files:* `internal/apps/autowire.go`, `internal/apps/autowire_test.go`, `internal/seed/seed.go`, `internal/seed/seed_test.go`
  - *Deliverables:* Implement Step 1–7 auto-wiring sequence from [`03` §2](./03_app_catalog_media_vm_and_backups.md) (parse `config.xml` API keys, wire Prowlarr↔Radarr/Sonarr/Lidarr↔qBittorrent/Gluetun↔Bazarr↔Seerr↔Jellyfin) with mock HTTP server unit tests; implement Argon2id + AES-256-GCM encrypted `solar-seed.enc` export & parse/restore.
  - *Acceptance:* `go test -v -race ./internal/apps/... ./internal/seed/...` passes 100%.
- [ ] **`P0-05` End-to-End Quiet 2-VM Reformat Verification**
  - *Deliverables:* Boot two local Debian VMs → run `installer/bootstrap.sh` → pair `solar-worker` into `solar-hub` → deploy `media-suite` + test VPN kill-switch → export `solar-seed.enc` → wipe `solar-hub` VM → restore cleanly in `< 5 minutes`.

---

### Phase 1 — SolarOS Command Deck UI, SQLite Core, Smart Storage, Domains & Safe Updates *(MVP)*
- [ ] **`P1-01` Pure-Go SQLite Persistence & Auth Layer**
  - *Files:* `internal/db/{db.go,migrations/001_init.sql}`, `internal/auth/{auth.go,middleware.go}`
  - *Deliverables:* Migrate from JSON state file to `modernc.org/sqlite` using full schema in [`02` §2](./02_base_os_and_system_architecture.md), Argon2id local admin login + optional Pocket ID OIDC hook.
- [ ] **`P1-02` Smart Storage, Drive Certification & Enterprise SAS Auto-Fix Engine**
  - *Files:* `internal/storage/{disks.go,zfs.go,flexpool.go,shares.go,sas.go}`
  - *Deliverables:* `lsblk` + `smartctl -j` probe, SMR warning DB, 520-byte SAS T10-PI detector + `sg_format` trigger, smart ZFS (`single`/`mirror`/`raidz1`/`raidz2` + RAIDZ expansion) & FlexPool (`MergerFS+SnapRAID`) builder, Public/Private SMB/NFS/Time Machine share manager.
- [ ] **`P1-03` 20-Point Hardware Health & Diagnostics Engine**
  - *Files:* `internal/health/{diagnostics.go,sensors.go,advisories.json}`
  - *Deliverables:* Implement all 20 checks from [`02` §5](./02_base_os_and_system_architecture.md) (ZFS, SMART, NVMe wear, CPU/GPU/HDD temps, IPMI fans, ECC EDAC, UPS NUT/PeaNUT, NIC, DNS, VPN leak check, Hardware Advisories) + background Deep Check runner.
- [ ] **`P1-04` 3-Tier App Catalog Engine + Pre-Update ZFS Snapshot Rollback**
  - *Files:* `internal/apps/{catalog.go,deployer.go,updater.go}`, `catalog/apps/{immich,vaultwarden,adguard-home,pocket-id,beszel,scrutiny,peanut,uptime-kuma,karakeep,homebox}/manifest.yaml`
  - *Deliverables:* Load Tier 1 Stacks + Tier 2 YAML blueprints + Tier 3 raw Compose importer; pre-update ZFS dataset snapshot + 60s healthcheck + automatic rollback; ZFS-safe Debian OS update checker (`internal/updates/`).
- [ ] **`P1-05` 1-Click Cloudflare Tunnels & Solar Anywhere Ingress Engine**
  - *Files:* `internal/ingress/{cloudflare.go,relay.go,devices.go}`
  - *Deliverables:* Automated Cloudflare v4 Tunnel creation + ingress push + proxied DNS CNAME + WAF Country GeoIP + AdGuard Split-DNS sync + Immich `<95MB` chunk override; optional 1-click Pangolin/WireGuard VPS relay provisioner + Smart TV Device Approval API.
- [ ] **`P1-06` SvelteKit Command Deck UI (`web/command-deck/`)**
  - *Files:* `web/command-deck/` embedded into `cmd/solar-hub` via `//go:embed`
  - *Deliverables:* Obsidian/Solar design system from [`01` §6](./01_vision_and_competitive_analysis.md), First-Boot 4-Screen Wizard (with Quick-Setup Stacks + Restore Solar Seed), Multi-Node Cluster Overview, Storage & Health Diagnostics UI, App Store, VPN Wizard, and 1-Click Domains/Anywhere UI.
  - *Phase 1 Gate:* Non-technical user creates a ZFS pool, connects a Cloudflare domain, and deploys Full Media Stack + Immich purely via the Web UI with zero terminal commands.

---

### Phase 2 — Custom Media UI, Rip Cleaner & Moddable Game Servers *(Daily-Driver Polish)*
- [ ] **`P2-01` Custom Media Frontend UI (`web/media-ui/`)**
  - *Files:* `web/media-ui/` (served at `/watch` or `watch.yourdomain.com`)
  - *Deliverables:* Clean Netflix/Apple TV-grade frontend over Jellyfin REST API (hero banner, Continue Watching, fast search, `hls.js` + Direct Play, audio/subtitle picker, Skip Intro).
- [ ] **`P2-02` Deterministic DVD/Blu-ray Rip Cleaner (`internal/ripcleaner/`)**
  - *Files:* `internal/ripcleaner/{watcher.go,sanitizer.go,tmdb.go}`
  - *Deliverables:* Watches `/mnt/solar/data/media/rips-inbox/`, runs `ffprobe` + junk tag scrubber + `mkvpropedit` metadata cleanup + TMDB match (`>=0.95` auto-file, `<0.95` 1-click Approval Card), pairs seamlessly with ARM container.
- [ ] **`P2-03` Moddable Game Server Engine (`internal/arcade/` + `catalog/games/`)**
  - *Files:* `internal/arcade/{manager.go,modrinth.go,curseforge.go,steamcmd.go}`, `catalog/games/{minecraft,palworld,valheim,satisfactory,rust,cs2,zomboid,terraria-tmod,hytale,l4d2,cod4x,sons-of-the-forest,7dtd,ark,enshrouded,factorio,vrising,stardew,subnautica-nitrox,romm}.yaml`
  - *Deliverables:* 1-click deploy onto any cluster node, Modrinth/CurseForge/Workshop mod browser, automatic pre-mod ZFS world snapshot + 1-click rollback, live WebSocket console, and game join links (`mc.yourdomain.com`).
  - *Phase 2 Gate:* Messy ripped movie in `rips-inbox` auto-cleans and plays in Custom Media UI; modded Fabric Minecraft server with 3 mods deploys and rolls back cleanly in `< 2 minutes`.

---

### Phase 3 — Blank-PC Debian ISO & Any-OS Incus VM + 1-Click GPU Passthrough
- [ ] **`P3-01` Unattended SolarOS Debian ISO Builder (`installer/build-iso.sh`)**
  - *Files:* `installer/{build-iso.sh,preseed.cfg.tmpl,tui-installer.sh,systemd/solar-hub.service}`
  - *Deliverables:* Dockerized Debian `live-build` ISO with 1-screen Hub/Worker selector, safe boot-SSD picker, pre-enabled `iommu=pt` + `vfio-pci`, booting directly to `http://solar.local:7070` + QR code.
- [ ] **`P3-02` Two-Tier Incus VM Engine (`internal/vms/`)**
  - *Files:* `internal/vms/{incus.go,catalog.go,console.go}`, `catalog/vms/{bazzite,cachyos,fedora,linux-mint,ubuntu,windows11,haos}.yaml`
  - *Deliverables:* Curated 1-click VMs + Bring-Any-ISO URL/upload/Community Image Server + auto UEFI/TPM/VirtIO + WebSocket SPICE/noVNC console.
- [ ] **`P3-03` 1-Click Dynamic GPU & PCIe Passthrough (`internal/vms/vfio.go`)**
  - *Files:* `internal/vms/vfio.go`, `internal/vms/vfio_test.go`
  - *Deliverables:* IOMMU group scanner + human-readable GPU+Audio cards + 4-point safety guardrail + dynamic host↔`vfio-pci` driver switch (zero GRUB editing!) + auto-reclaim GPU on VM stop + full USB controller passthrough + Sunshine/Moonlight option.
  - *Phase 3 Gate:* Boot blank VM from `solaros.iso` with zero manual Debian clicks; deploy both a curated CachyOS/Bazzite VM and a custom uploaded ISO right in the browser.

---

### Phase 4 — Clustered Local AI NAS, HIVE Offload, Buddy Backup & v1.0 Launch
- [ ] **`P4-01` Host-Integrated AI Indexer & Hybrid RRF Search (`ai-engine/indexer/`)**
  - *Files:* `ai-engine/indexer/{app.py,schema.sql,extractors.py,search.py,immich_bridge.py}`
  - *Deliverables:* Per-share opt-in watcher, SQLite job queue, SigLIP + BGE/Nomic + RapidOCR + faster-whisper pipelines, RRF hybrid search `<200 ms`, transparent failure log, **"Force Re-Index / Retry Failed"** button, and manual-review Duplicate Finder.
- [ ] **`P4-02` Cross-Platform Solar HIVE Offload Worker (`ai-engine/hive-worker/`)**
  - *Files:* `ai-engine/hive-worker/{worker.py,game_detect.py}`
  - *Deliverables:* Batch lease client (`120s` TTL), CUDA/ROCm/DirectML/MPS GPU acceleration, auto-pause when user launches a game on Windows/Linux, automatic Ollama RAG tab when AI PC is online.
- [ ] **`P4-03` Zero-Knowledge Encrypted Buddy Backup & Recovery (`internal/backup/`)**
  - *Files:* `internal/backup/{peer.go,sync.go,restore.go,recovery_kit.go}`
  - *Deliverables:* Mutual WireGuard/Tailscale pairing, ZFS quota enforcement, client-side AES-256-GCM encryption, Full/Smart/Custom bandwidth throttling, **Non-Destructive Folder Restore**, and printable **Emergency Recovery Kit** whole-server restore.
- [ ] **`P4-04` Production PowerEdge + AI PC Rollout & Public v1.0 Release**
  - *Deliverables:* Deploy full SolarOS cluster on real Dell PowerEdge + AI PC + Laptop, verify rolling GitHub Releases updater, record demo walkthrough, tag `v1.0.0`!
