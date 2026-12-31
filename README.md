# SolarOS

> **A free, open-source, reformat-proof Home Server, Multi-Device Cluster & Local AI NAS Platform — built on pure Debian + OpenZFS + Incus + Docker.**

SolarOS unites your storage server (e.g., Dell PowerEdge), AI/GPU PC, and laptops under **one clean, local-first dashboard**—combining HexOS-level simplicity with real multi-device clustering, 1-click curated Docker stacks, moddable game servers, any-OS VMs with 1-click GPU passthrough, 1-click Cloudflare Tunnels / self-hosted Relay remote access, encrypted Buddy Backups, and a fast deterministic local AI search engine.

**100% open source. Zero paywalls. Zero drive caps. Zero enterprise nag popups.**

---

## Architecture Blueprint & Agent Handoff Docs

Start with [`CLAUDE.md`](./CLAUDE.md) (master engineering & AI-agent handoff guide with invariants, commands, and current ticket status) and the five implementation-grade specs in [`docs/`](./docs):

1. [`01_vision_and_competitive_analysis.md`](./docs/01_vision_and_competitive_analysis.md) — Vision, feasibility check, HexOS/Proxmox/Unraid/TrueNAS teardown, and LTT AI NAS lessons.
2. [`02_base_os_and_system_architecture.md`](./docs/02_base_os_and_system_architecture.md) — Pure Debian + OpenZFS + Incus + Docker cluster design, Solar Seed recovery, per-part hardware health & diagnostics, and ZFS-safe free updates.
3. [`03_app_catalog_media_vm_and_backups.md`](./docs/03_app_catalog_media_vm_and_backups.md) — Auto-wired Media Stack + custom Jellyfin UI, 3-Tier App Catalog, moddable Game Servers, 1-Click Cloudflare Tunnels / Solar Anywhere Relay, Any-OS Incus VMs + 1-Click GPU Passthrough, and Encrypted Buddy Backups.
4. [`04_local_ai_nas_engine.md`](./docs/04_local_ai_nas_engine.md) — Cluster-native hybrid semantic search (images/video/PDFs/OCR + Immich federation + Force Re-Index + AI PC GPU offloading).
5. [`05_anti_graveyard_roadmap_and_mvp.md`](./docs/05_anti_graveyard_roadmap_and_mvp.md) — Strict phase-gated roadmap & quiet VM/laptop test strategy.

---

## Repository Layout

```text
solar-os/
├── cmd/
│   ├── solar-hub/            # Primary cluster controller & live Phase 0 dashboard
│   └── solar-agent/          # Lightweight worker agent for secondary PCs/laptops
├── internal/
│   └── cluster/              # Node pairing, token auth & live hardware heartbeats
├── catalog/
│   └── stacks/
│       └── media-suite/      # Zero-friction Docker Compose media stack + manifest
├── installer/
│   └── bootstrap.sh          # Phase 0 Debian + OpenZFS + Docker + /mnt/solar setup
├── docs/                     # Complete SolarOS architecture & planning docs
└── solar-seed.example.yaml   # Declarative reformat-proof rebuild blueprint
```

---

## Testing SolarOS Right Now (3 Ways)

### Option 1: 1-Click Deploy on a TrueNAS SCALE VM in Proxmox *(Recommended)*
1. Spin up a **TrueNAS SCALE Community Edition (24.10+ / 25.04+)** VM in Proxmox (4 GB+ RAM, 20 GB boot disk + 2–3 extra virtual disks to test ZFS pools).
2. In TrueNAS → **Apps → Discover Apps → Custom App → Install via YAML**, paste [`deploy/truenas-compose.yml`](./deploy/truenas-compose.yml) (pulls `ghcr.io/solarr-hub/solar-hub:latest` automatically)—or over TrueNAS SSH run:
   ```bash
   curl -fsSL https://raw.githubusercontent.com/solarr-hub/solar-os/main/installer/install-on-truenas.sh | sudo bash
   ```
3. Open `http://<truenas-vm-ip>:7070`, click **Connect TrueNAS**, enter `https://127.0.0.1` + an API key from TrueNAS → **Settings → API Keys**.

### Option 2: Boot the Standalone Unattended Debian ISO in Proxmox
Paste into **Proxmox → ISO Images → Download from URL**:
```text
https://github.com/solarr-hub/solar-os/releases/download/preview-latest/solaros-amd64.iso
```

### Option 3: Instant Silent Local Preview on Windows (Zero VM Required)
```powershell
powershell -ExecutionPolicy Bypass -File scripts\run-local-preview.ps1
```
Open `http://localhost:7070`. *(Note: the custom Jellyfin client lives as its own standalone Docker app in [`apps/media-client/`](./apps/media-client) and publishes to `ghcr.io/solarr-hub/solar-media:latest`.)*

---

## Phase 0 Manual Debian Quickstart (2-VM Cluster)

Test the entire Phase 0 cluster quietly on two Debian 12/13 VMs (VirtualBox, Hyper-V, VMware, or QEMU):

1. **Bootstrap the Hub node (Debian VM #1):**
   ```bash
   sudo bash installer/bootstrap.sh --role hub
   ```
2. **Build & run `solar-hub`:**
   ```bash
   go run ./cmd/solar-hub --listen :7070
   ```
   Open `http://<hub-ip>:7070` in your browser to see the cluster dashboard and generate a join token.
3. **Join a Worker node (Debian VM #2 / Laptop / AI PC):**
   ```bash
   go run ./cmd/solar-agent --hub http://<hub-ip>:7070 --token <JOIN_TOKEN> --role compute
   ```
4. **Launch the unified Media Stack:**
   ```bash
   cd catalog/stacks/media-suite
   cp .env.example .env
   docker compose up -d
   ```

---

## License

MIT License — see [`LICENSE`](./LICENSE).
