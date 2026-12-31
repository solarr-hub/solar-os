# 05 — SolarOS Anti-Graveyard Roadmap & Quiet Test Plan

> [!WARNING]
> **The Anti-Graveyard Contract:**  
> SolarOS has a **massive, exciting vision**—clustering, custom streaming UI, moddable game servers, custom domains, VM catalog, and local AI. The **only** way it finishes instead of joining the graveyard is strict **phase gating**: every phase produces a standalone working release you actually use, and **you never start Phase *N+1* until Phase *N* passes its Definition of Done.**

---

## 1. Quiet Hardware & Testing Strategy (Zero Midnight Jet-Engine Noise!)

Your real hardware maps cleanly into a **two-stage rollout**, so you never need to turn on a noisy/broken Dell PowerEdge at midnight just to build and test SolarOS:

| Stage | Hardware Used | Noise Level | What It Tests |
| :--- | :--- | :---: | :--- |
| **Dev & Phases 0–2** *(Start Now!)* | **2 lightweight Debian VMs** on your Windows PC (VirtualBox / Hyper-V / QEMU) — OR **1 VM + your quiet Laptop** | **Silent** | Simulates your exact **2-node SolarOS Cluster** (`node-hub` with 2 virtual data disks + `node-compute`), ZFS pools, Docker stacks, Solar Cinema UI, domains, and Solar Seed reformat recovery! |
| **Real Deployment (Phase 2+)** | **Repaired Dell PowerEdge** *(Storage Hub)* + **Upcoming AI PC** *(GPU/AI Node)* + **Laptop** *(Edge Node)* | Production | Flash the exact tested SolarOS image, import your **Solar Seed**, attach real drives, and pair your AI PC into the cluster in 30 seconds! |

---

## 2. Tech Stack (Lean, Modern, Single-Binary Core)

| Component | Stack | Why |
| :--- | :--- | :--- |
| **Hub & Node Agent (`solar-hub` / `solar-agent`)** | **Go** *(single static binary)* | Tiny (~25 MB RAM), compiles in seconds, native libraries for Incus REST API, Docker Engine SDK, ZFS/SMART CLI wrappers, SQLite, gRPC/WebSockets, and embeds the entire Web UI via `//go:embed`. |
| **SolarOS Command Deck & Custom Media UI** | **SvelteKit + TypeScript + Tailwind CSS** | Blazing fast, clean component architecture, super enjoyable to design a sleek Netflix/HexOS-grade aesthetic. |
| **Cluster State & Job Queue** | **SQLite (WAL mode)** on Hub + **WireGuard / Tailscale** mesh | Zero bloated Kubernetes/etcd/Corosync overhead; worker nodes can sleep/wake anytime without breaking quorum. |
| **Storage & Virtualization Engines** | **OpenZFS + MergerFS/SnapRAID** (Storage), **Incus** (KVM VMs), **Docker Compose** (Curated Stacks) | 100% pure Debian standard packages—zero vendor lock-in. |
| **Ingress & Custom Domains** | **Caddy** (auto-SSL) + **Cloudflare Tunnel / API** | 60-second custom domain setup with zero port forwarding. |
| **AI Worker (`solar-ai`)** | **Python (FastAPI + ONNX/OpenVINO/CUDA)** + **Qdrant** *(or `sqlite-vec` + FTS5)* + **Ollama** | Runs cleanly on Debian AI nodes *and* as a lightweight Windows HIVE worker on your gaming/AI PC. |

---

## 3. Clean Monorepo Structure (`solar-os/`)

```text
solar-os/
├── cmd/
│   ├── solar-hub/            # Primary cluster controller + embedded Command Deck UI
│   └── solar-agent/          # Lightweight worker agent for secondary PCs/laptops
├── internal/
│   ├── cluster/              # Node pairing, heartbeat, capability discovery (CPU/GPU/disks)
│   ├── storage/              # SMART checks, ZFS pools, FlexPool, SMB/NFS auto-shares
│   ├── apps/                 # Curated stacks, VPN Gluetun wiring, ZFS snapshot rollbacks
│   ├── arcade/               # Game servers + Modrinth/CurseForge/Workshop mod manager
│   ├── vms/                  # Incus REST API client + 1-click OS templates & GPU check
│   ├── ingress/              # Caddy + Cloudflare API/Tunnel 60-second domain manager
│   ├── seed/                 # Encrypted Solar Seed export & automatic reformat restore
│   └── ripcleaner/           # Deterministic local DVD/Blu-ray metadata & tag sanitizer
├── web/
│   ├── command-deck/         # SolarOS main cluster & server management UI
│   └── media-ui/             # Our custom Netflix/Apple TV-grade frontend over Jellyfin Core
├── catalog/
│   ├── stacks/               # Declarative YAML stack blueprints (full *arr media, photos, security)
│   ├── games/                # Game server blueprints (Minecraft, Palworld, etc.)
│   └── vms/                  # Curated Incus VM profiles + universal Any-ISO engine
├── ai-engine/
│   ├── indexer/              # Host-integrated hybrid search daemon
│   └── hive-worker/          # Cross-platform LAN GPU offload worker (Linux/Windows/Mac)
├── installer/                # Unattended Debian SolarOS ISO builder (`live-build`/Preseed)
└── docs/                     # These 5 SolarOS architecture docs
```

---

## 4. Five-Phase Anti-Graveyard Roadmap

```mermaid
flowchart LR
    P0["Phase 0: Quiet 2-VM Cluster + Full Media Stack + Seed"] --> P1["Phase 1: Command Deck UI + Auto Storage + Domains + VPN"]
    P1 --> P2["Phase 2: Custom Media UI + Rip Cleaner + Moddable Game Servers"]
    P2 --> P3["Phase 3: Unattended Debian ISO + Any-OS Incus VM Engine"]
    P3 --> P4["Phase 4: Clustered Local AI + Buddy Backup + v1.0"]
```

### Phase 0 — Quiet Weekend Proof-of-Life *(Days 1–3)*
*Goal: Prove Debian + OpenZFS + Docker + 2-node pairing + full auto-wired TechHut media stack works silently in VMs.*
- [ ] Spin up 2 tiny quiet Debian VMs (`solar-hub` with 2 virtual data disks, `solar-worker` simulating your AI PC/laptop).
- [ ] Write the bootstrap script & tiny Go `solar-hub` + `solar-agent` pairing prototype: Node 2 joins via a 1-line token and reports CPU/RAM/GPU/Disks live.
- [ ] Build the declarative **Full Media Stack** (`Jellyfin Core`, `Radarr`, `Sonarr`, `Prowlarr`, `Lidarr`, `Bazarr`, `qBittorrent + Gluetun VPN`, `Jellyseerr`) over unified `/mnt/solar/data` hardlinks—with **automatic API cross-wiring** so zero API keys are pasted manually—plus `solar-seed.yaml` export/re-import test.
- **Definition of Done:** Wipe `solar-hub` VM, re-run bootstrap + import `solar-seed.yaml`, and watch your storage pool, SMB share, and entire pre-wired `*arr` + Jellyfin stack come back live automatically in <5 minutes!

### Phase 1 — SolarOS Command Deck MVP + Storage + Domains *(Weeks 2–4)*
*Goal: The gorgeous HexOS-style dashboard controlling your whole cluster.*
- [ ] Build **Command Deck UI** (SvelteKit embedded in Go): Multi-node cluster overview (live CPU/RAM/GPU/Disk cards for every connected machine).
- [ ] **Smart Storage Wizard:** Auto-detect drives, SMART health, 1-click ZFS Pool / FlexPool creation, and automatic SMB/NFS sharing across the cluster.
- [ ] **App Engine + VPN Wizard + Safe Rollbacks:** 5 starter stacks (Full Media Suite, Immich, Vaultwarden, Home Assistant, FileBrowser), guided WireGuard `.conf` upload w/ leak test, and automatic pre-update ZFS snapshots + rollback.
- [ ] **60-Second Custom Domains & Wildcard SSL:** Paste Cloudflare API token → automatic `*.yourdomain.com` HTTPS certs (Caddy DNS-01 + DDNS/Tunnel/Tailscale) for both LAN and remote access.
- **Definition of Done:** Your dad (or any friend) can deploy a storage pool, connect a custom domain with HTTPS, and launch the full media stack + Immich purely from the web UI without opening a terminal.

### Phase 2 — Custom Media UI + Rip Cleaner + Moddable Game Servers *(Weeks 5–7)*
*Goal: The super-fun signature apps you'll use every single day.*
- [ ] Build our **Custom Media UI** over Jellyfin's REST API (hero banners, continue watching, fast search, library status, skip intro—zero clunky stock Jellyfin UI).
- [ ] Build **Rip Cleaner**: Deterministic watcher for `/rips-inbox/` stripping stray release-group/Amazon tags + 1-click Before → After approval UI.
- [ ] Build **Game Servers + Mod Manager**: 1-click Minecraft & Palworld servers + integrated **Modrinth / CurseForge** 1-click mod browser + automatic pre-mod ZFS world snapshots + domain/join link.
- **Definition of Done:** Drop a messy ripped movie into `rips-inbox` → cleaned & streamable in our custom Media UI in under a minute; spin up a modded Fabric Minecraft server with 3 mods in under 2 minutes.

### Phase 3 — True Blank-PC Debian ISO & "Install Any VM" Incus Engine *(Weeks 8–9)*
*Goal: Plug a USB into a blank machine → complete SolarOS node + deploy any OS VM.*
- [ ] Build unattended **SolarOS Debian ISO** (`installer/build-iso.sh`) with clean Hub vs. Worker boot menu.
- [ ] Integrate **Two-Tier Incus VM Engine**: 1-click curated profiles (**Bazzite, CachyOS, Fedora, Linux Mint, Windows 11**) PLUS **paste any `.iso` URL / upload any `.iso` / search Incus Community Images** with auto-detected UEFI/TPM/VirtIO + browser console + guided IOMMU/GPU passthrough check.
- **Definition of Done:** Boot a blank VM from `solaros-v0.3.iso` with zero manual Debian clicking → spin up a curated CachyOS/Bazzite VM *and* boot a custom uploaded `.iso` right in the browser console.

### Phase 4 — Clustered Local AI NAS + Buddy Backup + v1.0 Launch *(Weeks 10–12)*
*Goal: Connect your real AI PC & PowerEdge, beat Zettlab/UGREEN/HexOS, and ship v1.0.*
- [ ] Build `solar-ai` host-integrated hybrid semantic search (OCR/PDFs + SigLIP/CLIP images/video + Immich federation) with full job transparency and **Force Re-Index / Retry Failed** controls.
- [ ] Ship cross-platform **Solar HIVE Worker** (Linux/Windows) so your **AI PC** auto-accelerates indexing & local Ollama RAG Q&A whenever it's awake.
- [ ] Build **Encrypted Buddy Backup** (zero-knowledge peer-to-peer offsite backups with friend/family pairing codes & quotas).
- **Definition of Done:** Full PowerEdge + AI PC + Laptop SolarOS cluster running your media, custom domains, modded game servers, local AI search, and encrypted offsite backups daily!

---

## 5. Ready When You Are (Zero Rush Tonight!)

It's past midnight—no need to touch the loud PowerEdge tonight! Whenever you're ready to start **Phase 0** quietly:
1. Tell me **what folder path on your PC** you want us to create the fresh `solar-os` repo in.
2. Confirm whether you want to test Phase 0 using **VirtualBox / Hyper-V / VMware on Windows** (totally silent) or on your **quiet laptop**.
