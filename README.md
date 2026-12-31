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

## Testing SolarOS Right Now (2 Easy Ways)

### Option 1: Test the Real Bootable ISO in a Proxmox VE VM *(Recommended)*
Every push to `main` builds a real hybrid UEFI + BIOS Debian ISO via GitHub Actions and publishes it to the rolling **`preview-latest`** release:
1. In **Proxmox VE** → click your ISO storage (e.g., `local`) → **ISO Images** → **Download from URL**:
   ```text
   https://github.com/solarr-hub/solar-os/releases/download/preview-latest/solaros-amd64.iso
   ```
2. Create a VM: **2+ vCPU**, **4 GB+ RAM**, **20 GB+ boot disk** (plus optional extra virtual disks to test ZFS RAID pools!), attach `solaros-amd64.iso`, and click **Start**.
3. Wait ~4–6 minutes for the unattended installer to finish & reboot → the VM console prints your live URL:
   - **Command Deck:** `http://<vm-ip>:7070`
   - **Custom Media UI:** `http://<vm-ip>:7070/watch`
   - **SSH:** `solar` / `solar`

### Option 2: Instant Silent Local Preview on Windows (Zero VM Required)
```powershell
powershell -ExecutionPolicy Bypass -File scripts\run-local-preview.ps1
```
Then open `http://localhost:7070` (Command Deck) and `http://localhost:7070/watch` (Custom Media UI).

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
