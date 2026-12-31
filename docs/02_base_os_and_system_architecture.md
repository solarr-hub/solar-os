# 02 — SolarOS Base OS, Clustering & System Architecture

**Base OS Decision (Locked In):** **Pure Debian (12/13) + OpenZFS + Incus (VMs/LXC) + Docker Compose + WireGuard/Tailscale Mesh** — *no Proxmox VE dependency.*

---

## 1. Why Pure Debian + Incus Beats Proxmox for SolarOS

| Architecture Need | Proxmox VE | **Debian + OpenZFS + Incus + Docker (SolarOS)** |
| :--- | :--- | :--- |
| **Heterogeneous Clustering** *(PowerEdge + AI PC + Laptop)* | Requires 3+ always-on nodes for Corosync quorum; turning off a laptop or AI PC can stall cluster writes. | **Hub-and-Spoke / Mesh Cluster:** One primary node (e.g., PowerEdge) holds cluster state; worker nodes (AI PC, Laptop) join/sleep/wake gracefully at any time without breaking anything! |
| **API-First Automation** | Built around a legacy Perl/ExtJS web UI; mixing Docker onto the host is discouraged. | **100% API-First:** Incus provides a super-clean REST API for KVM VMs + system containers, while native Docker runs curated apps side-by-side cleanly. |
| **Zero-Click Installer & Branding** | Bound to Proxmox's ISO structure and enterprise-repo nag popups. | **100% Ours:** Clean Debian Preseed / `live-build` unattended ISO branded as **SolarOS** from BIOS boot to Web Command Deck. |
| **Reformatting Speed** | Rebuilding a Proxmox node + cluster keys + storage configs is tedious. | **Solar Seed Recovery:** Wipe any node, boot SolarOS USB, paste your 1-line Cluster Join Token or restore your encrypted Seed file—back online in minutes. |

---

## 2. Multi-Device Cluster Architecture ("The Solar System")

Every machine in your home gets a clear **Node Role**—all controlled from **one single SolarOS Dashboard**:

```mermaid
flowchart TD
    User["Your Browser / Phone / TV (solar.yourdomain.com)"] --> UI["SolarOS Command Deck UI (SvelteKit + TypeScript)"]
    UI --> Hub["Primary Hub Node: e.g. Dell PowerEdge (solar-hub daemon)"]

    subgraph CoreNode["Storage & Core Node (Always-On Server)"]
        Hub --> ZFS["Storage Engine (OpenZFS / FlexPool + SMART + SMB/NFS)"]
        Hub --> Ingress["Solar Ingress (Caddy Auto-SSL + Cloudflare Tunnel / Tailscale)"]
        Hub --> CoreApps["Always-On Docker Stacks (Media/*arr+VPN, Immich, Game Servers)"]
        Hub --> Seed["Encrypted Solar Seed Config + ZFS Snapshots"]
    end

    Hub <-->|Encrypted WireGuard/Tailscale Mesh + gRPC/REST| AINode["AI Compute Node: Your AI PC (solar-agent)"]
    Hub <-->|Encrypted Mesh| EdgeNode["Edge / Dev Node: Your Laptop or Mini-PC (solar-agent)"]

    subgraph GPUWorker["AI Compute Node Capabilities"]
        AINode --> Ollama["Local LLMs (Ollama / llama.cpp)"]
        AINode --> HIVE["HIVE AI Indexer (Fast Photo/Doc/Video Embeddings)"]
        AINode --> Transcode["Remote Hardware Transcoding & Bazzite Cloud Gaming VMs"]
    end

    subgraph EdgeWorker["Laptop / Secondary Node Capabilities"]
        EdgeNode --> DevVMs["Test VMs / Overflow Game Servers / Local Dev Containers"]
    end
```

### How Adding a New Device Works (30 Seconds)
1. In the SolarOS Dashboard, click **"+ Add Device to Cluster"** → displays a short pairing command & QR code (e.g., `curl -sSL https://get.solaros.dev/join | sudo sh -s -- --token XYZ-9482`).
2. Run it on your **AI PC**, **Laptop**, or any spare Linux box (or boot the SolarOS ISO and pick *"Join Existing Cluster"*).
3. The new machine auto-reports its **CPU, RAM, GPU (NVIDIA/AMD/Intel), and disks** into your single dashboard!
4. When you deploy an app, AI model, VM, or game server, SolarOS automatically recommends the best node (e.g., *"Detected RTX/AI GPU on AI-PC → Deploy Local AI & Bazzite here; mount media from PowerEdge over fast LAN NFS"*).

> [!TIP]
> **Windows/macOS "Guest Node" Support:** Even if your AI PC or laptop stays on **Windows** for daily gaming, you can install our lightweight **Solar HIVE Agent** for Windows so it still shows up in your SolarOS dashboard and lends its GPU for fast AI indexing/Ollama whenever you aren't gaming!

---

## 3. Zero-Click Installer & Reformat-Proof "Solar Seed"

Because you reformat machines frequently, **zero-pain rebuilds** are a core engineering requirement:

### Fresh Install Flow (Blank Computer → Ready in ~5 Minutes)
1. Boot from the **SolarOS ISO** (custom unattended Debian Bookworm/Trixie live installer).
2. Clean 1-screen TUI asks **only**: *"Start New SolarOS Hub"* or *"Join Existing Cluster"* + pick the boot disk (safely highlighting small SSDs so giant media drives aren't wiped accidentally!).
3. Installs minimal Debian + OpenZFS + Incus + Docker + `solar-agent` automatically (~3–5 minutes).
4. Displays `http://solar.local` + a QR code on the monitor.
5. Open on your phone/laptop → 4-step **Web Onboarding Wizard** (or click **"Restore from Solar Seed"** to skip setup completely!).

### "Solar Seed" (Instant Reformat Recovery)
- SolarOS continuously maintains a clean, declarative **`solar-seed.yaml`** (encrypted with your passphrase, auto-backed up to your Buddy Backup friend, another cluster node, or a downloadable file):
  - All installed apps, custom settings, and stack links
  - Custom domain & Cloudflare/Caddy ingress routes
  - VPN WireGuard config & kill-switch bindings
  - Game server configs & mod lists
  - Existing ZFS pool UUIDs (so SolarOS **imports your existing media drives intact without wiping data!**)
- **After reformatting your OS drive:** Boot SolarOS → upload `solar-seed.enc` → SolarOS re-imports your ZFS data pools untouched, re-pulls every container/mod, restores app configs from snapshot, reconnects your domain, and you're back to 100% in ~10 minutes.

---

## 4. Automatic Drive Detection & Smart RAID Engine

| Detected Drives | SolarOS Recommendation | Plain-English UI Summary |
| :--- | :--- | :--- |
| **1 Drive** | Single ZFS Pool *(upgradeable to Mirror later)* | *"Full capacity now. Add a matching drive anytime for failure protection."* |
| **2 Matching Drives** | **ZFS Mirror (RAID 1)** | *"Survives 1 drive dying with zero data loss."* |
| **3–5 Matching Drives** | **ZFS RAIDZ1** | *"Survives 1 drive failure while keeping 67–80% usable space."* |
| **6+ Matching Drives** | **ZFS RAIDZ2** | *"Survives 2 simultaneous drive failures—built for big PowerEdge bays."* |
| **Mismatched Drives** *(e.g. 2 TB + 4 TB + 8 TB)* | **FlexPool (`MergerFS + SnapRAID`)** | *"Unraid-style mixed-drive pool: uses every gigabyte with scheduled parity protection."* |

- **Drive Certification & Enterprise SAS Auto-Fix *(Inspired by HexOS Docs)*:**
  - Before trusting newly inserted/used drives, SolarOS runs a background **Drive Certification** check that automatically warns about **SMR hard drives** (which destroy ZFS rebuild speeds), worn-out QLC SSDs, or bad SMART sectors.
  - **Dell PowerEdge Lifesaver:** Automatically detects used enterprise SAS drives stuck in **520-byte / T10 Protection Information (DIF)** formatting and offers a 1-click reformat to standard 512-byte sectors (`sg_format`) right in the UI!
- **1-Click ZFS RAIDZ Expansion:** Leverages OpenZFS 2.3+ native single-drive RAIDZ expansion so you can add one drive at a time to grow your pool without rebuilding from scratch.
- **Simple Folder & Share UX:** Create folders with clean **Public** vs. **Private (View Only / Full Access)** toggles, automatic Windows **SMB** & internal cluster **NFS** sharing, and a 1-click **macOS Time Machine** checkbox—no `smb.conf` editing.

---

## 5. Per-Part Hardware Health & Diagnostics Engine *(Cluster-Wide)*

Inspired by HexOS's *Health & Capabilities*, *Deep Check*, and *Hardware Advisories*—upgraded to monitor **every physical component inside every machine in your cluster** (Dell PowerEdge, AI PC, and Laptop):

### Every Component Monitored Live
| Hardware Component | What SolarOS Tracks | Data Source |
| :--- | :--- | :--- |
| **HDDs & NVMe SSDs** | Temperatures, SMART attributes, reallocated sectors, power-on hours, NVMe wear %, ZFS scrub errors | `smartctl` / `Scrutiny` engine / ZFS events |
| **CPU & Motherboard** | Per-core temps, clocks, VRM/board temps, chassis fan RPMs, thermal throttling | `lm-sensors` + Dell iDRAC / `ipmitool` |
| **System RAM (incl. ECC)** | Utilization, OOM-killer events, **ECC correctable & uncorrectable memory errors** *(huge for PowerEdge!)* | `rasdaemon` / Linux EDAC |
| **GPUs (AI PC & Hub)** | Temps, VRAM usage, power draw, hardware video encode/decode utilization | `nvidia-smi` / AMD `sysfs` / `intel_gpu_top` |
| **Power & UPS** | Wall wattage draw, UPS battery %, estimated runtime left, **auto-graceful shutdown before battery dies** | `NUT` / `PeaNUT` + IPMI |
| **Network Interfaces** | Link speed (1G/2.5G/10G), packet drops, live LAN/WAN throughput, DNS rebind checks | Linux netlink / `ethtool` |

### Three Signature Safety Utilities
1. **1-Minute Full Diagnostic Suite (20+ Checks):** Runs on-demand or nightly in the background (safe to close the browser—report persists!) checking pools, boot space, SMART, ECC/OOM logs, temperatures, NTP clock drift, Docker health, UPS state, and network/DNS health.
2. **Deep Check:** Simultaneously triggers every drive's hardware SMART self-test while running a ZFS scrub to verify 100% of stored bits—non-blocking so your apps and media keep streaming smoothly.
3. **Open Hardware Advisories:** Cross-references your detected motherboard, CPU, HBA, and NIC (`dmidecode`/`lspci`) against a local open-source JSON advisory list—flagging real pitfalls upfront (e.g., *Dell PERC RAID card needing HBA/IT mode for ZFS*, *Ryzen C-state idle freeze quirks*, or *buggy NIC drivers*).

---

## 6. Unified Directory Standard (Zero Permission Hell)

Every SolarOS storage node uses one clean, hardlink-friendly layout (owned by unified `solar:media` UID/GID `1000:1000`):

```text
/mnt/solar/
├── data/                        # Single unified mount = instant atomic moves & zero duplicate space
│   ├── media/
│   │   ├── movies/              # Clean movies -> Custom Media UI (Jellyfin Core)
│   │   ├── tv/                  # Clean TV shows -> Custom Media UI (Jellyfin Core)
│   │   ├── music/
│   │   └── rips-inbox/          # Drop ripped DVDs/Blu-rays -> auto-cleaned & renamed
│   └── downloads/
│       ├── complete/
│       └── incomplete/
├── photos/                      # Immich library (ZFS dataset with auto-snapshots)
├── documents/                   # Personal PDFs, notes, scans (SMB + AI indexed)
├── appdata/                     # One ZFS dataset per app (enables <1s pre-update snapshots!)
├── gameservers/                 # Solar Arcade worlds & mods (auto-snapshotted before mod updates!)
├── vms/                         # Incus KVM disk images (Bazzite, CachyOS, Fedora, Mint, Windows)
└── backups/
    ├── seeds/                   # Encrypted Solar Seed backups
    └── buddy-vault/             # Zero-knowledge encrypted storage for Buddy Backup peers
```

---

## 7. Consistent, 100% Free & Open-Source Update System

No paid enterprise repos, no Proxmox nag popups, and no gambling on blind `apt upgrade` or `:latest` Docker breaks:

- **100% Open Source Forever:** All SolarOS binaries, ISO builders, and curated catalog manifests publish openly via **GitHub Releases** and **GHCR (`ghcr.io`)** with cryptographic SHA-256 checksum verification—zero paywalls, zero drive limits, zero subscription gates.
- **Three-Track Unified Updates Page (Stable & Beta Channels):**
  1. **Base OS & Kernel Updates (ZFS-Safe Gating):** Pulls directly from free official Debian security repos. Before applying any kernel update, SolarOS verifies OpenZFS kernel module compatibility (`zfs-dkms` / prebuilt headers) so an update can **never** boot into a kernel missing ZFS!
  2. **SolarOS Core (`solar-hub` & `solar-agent`):** Signed single-binary updates rolled cleanly across your cluster (Hub updates first, then gracefully updates AI PC & Laptop nodes one by one—keeping instant previous-binary rollback on disk).
  3. **Curated Apps & Game Servers:** Automated **GitHub Actions CI** tests new container versions before promoting them to the **Stable** channel; every app update takes a `<1s` ZFS dataset snapshot first and auto-rolls back if its healthcheck fails.
- **Quiet Maintenance Windows:** Pick manual 1-click **"Update All"** or schedule automatic updates for a quiet window (e.g., *4:00 AM Sunday*), with plain-English release notes and zero surprises.
