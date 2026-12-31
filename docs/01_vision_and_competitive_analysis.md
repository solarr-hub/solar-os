# 01 — SolarOS Vision, Competitive Analysis & Non-Functional Requirements

> **Project Name:** **SolarOS** (`github.com/solarr-hub/solar-os`)  
> **One-Line Pitch:** A free, open-source, reformat-proof **Home Server & Multi-Device Cluster Platform** built on **Debian + OpenZFS + Incus + Docker**—uniting your storage server, AI PC, and laptops under one sleek local-first dashboard with 1-click curated stacks (full automated Jellyfin/`*arr`/VPN setup), our own clean custom Jellyfin UI, moddable game servers, any-OS VMs with 1-click GPU passthrough, 1-click Cloudflare Tunnels / self-hosted Relay remote access, encrypted Buddy Backups, per-part hardware diagnostics, and native local AI file search.

---

## 1. Feasibility Reality Check ("Making My Own OS: 1–10 Scale")

| Approach | Risk Score (1 = Safe, 10 = Graveyard) | Rationale |
| :--- | :---: | :--- |
| **Writing a kernel, filesystem, & media transcoder from scratch** | **9.5 / 10** | Guaranteed graveyard. Rebuilding Linux storage drivers, KVM, and FFmpeg takes massive teams years. |
| **Building SolarOS as a Unified Control Plane + Unattended Debian ISO + Custom Frontends** *(wrapping Debian, OpenZFS, Incus, Docker, Caddy/Pangolin, and Jellyfin Core)* | **4.0 / 10** *(Totally finishable with strict phase gates)* | Inherits decades of Linux/OpenZFS/KVM/Docker reliability while focusing 100% of engineering effort on the exact UX gaps people hate today. |

---

## 2. Competitive Teardown & Parity Matrix

| Capability | HexOS *(TrueNAS)* | Proxmox VE | Unraid | TrueNAS SCALE | **SolarOS *(Target)*** |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **Price & Open Source** | Paid (\$39–\$299, 4-drive cap on Personal) | Free + paid repo nag | Paid | Free | **100% Free & MIT Open Source** |
| **Local-First Dashboard (No Cloud Account)** | Cloud-first (`deck.hexos.com`) + Local add-on | Local (dated UI) | Local | Local (complex) | **100% Local-First Modern UI** |
| **Multi-Device Heterogeneous Clustering** *(PowerEdge + Sleeping AI PC + Laptop)* | Single-server focus | Rigid 3-node Corosync quorum | No | No | **Native Hub + Agent Mesh (Sleep-Safe!)** |
| **Auto Storage + Mismatched Drives + SAS Fix** | ZFS + SAS 520B fix | Manual CLI/UI | Easy mixed array | Manual ZFS | **ZFS RAIDZ Expansion + FlexPool + SAS 520B Auto-Fix** |
| **Full Auto-Wired Media/`*arr`/VPN Stack** | Individual apps | Manual | Community Apps | Manual | **1-Click Stack + Zero-Copy API Auto-Wiring** |
| **Custom Modern Media UI (Over Jellyfin Core)** | Fladder app only | No | No | No | **Fladder Day-1 + Custom Native Solar Media UI** |
| **Moddable Game Servers** | Arcade (20+ games) | Manual | Manual | Manual | **Declarative Blueprints + Modrinth/CurseForge + Pre-Mod Snapshots** |
| **Install Any VM + 1-Click GPU Passthrough** | VM Catalog + Guardrails | Manual GRUB/VFIO hex hell | Basic KVM | Basic | **Incus Curated + Any-ISO + Dynamic Host↔VM GPU Switch** |
| **Zero-Port-Forward Remote Access + Game Links** | Paid Anywhere (25–100 Mbps cap) | DIY | DIY | DIY | **Free 1-Click Cloudflare Tunnel + Uncapped Self-Hosted Pangolin Relay** |
| **Encrypted Buddy Backup (Folder & Full Server)** | Included (Beta) | Manual PBS | DIY | DIY | **Free AES-256 P2P + Non-Destructive Folder & Whole-Server Restore** |
| **Local NAS-Wide AI Search + PC GPU Offload** | Isolated containers only | DIY | DIY | DIY | **Host-Level Hybrid Search + Force Re-Index + AI PC HIVE Offload** |
| **Reformat-Proof Instant Rebuild** | Partial | Manual | USB config | Config upload | **Encrypted Declarative `Solar Seed` Full Cluster Restore** |

---

## 3. Engineering Lessons From the LTT AI NAS Video (Zettlab & UGREEN)

Linus Tech Tips' teardown of **Zettlab's AI NAS D4** (\$1.34M Kickstarter, ~\$550) and **UGREEN's AI NAS** (up to \$6,000) directly informs SolarOS's AI engine (full spec in [`04_local_ai_nas_engine.md`](./04_local_ai_nas_engine.md)):

1. **Zettlab's opaque slow indexing & missing override:** Took weeks on 6 TOPS, silently skipped files, refused to run when falsely "busy," and lacked a **Force Re-Index** button. → *SolarOS Fix:* Explicit job queue counters, per-file error log, **"Run Now (Ignore Idle)"**, **"Force Re-Index / Retry Failed"**, and automatic **AI PC GPU offload**.
2. **UGREEN & DIY TrueNAS Arc A380 tool-call hallucinations:** Small local LLMs broke when asked to run multi-step agentic tool calls just to locate files. → *SolarOS Fix:* **100% deterministic Hybrid Search (CLIP/SigLIP + OCR/PDF embeddings + BM25)** finds files in `<200 ms` with zero hallucinations; optional Ollama LLM sits strictly on top for grounded RAG Q&A.
3. **HexOS containerized AI isolation:** Containerized AI apps couldn't index NAS-wide storage cleanly. → *SolarOS Fix:* First-class host service with explicit per-share read-only opt-in toggles.
4. **Community goldmine (Immich + HIVE distributed indexing):** Don't reinvent Immich's photo/face ML—federate with Immich directly and offload heavy initial indexing to any idle PC/GPU in the cluster.

---

## 4. Target User Personas & Hardware Topology

### Primary Reference Setup (Real Target Hardware)
- **Storage & Core Hub (`solar-hub`):** Dell PowerEdge server (multi-bay SAS/SATA drives, ECC RAM, iDRAC/IPMI, UPS battery backup) — always-on 24/7 storage, ZFS pools, Media stack, Ingress hub, Buddy Backup host.
- **AI & GPU Compute Node (`solar-ai`):** Dedicated AI PC with discrete GPU — runs Ollama/Open WebUI, HIVE high-speed AI indexing, Wolf game streaming, heavy modded game servers, and Bazzite/Windows GPU-passthrough VMs. *May sleep/reboot without affecting Hub availability.*
- **Edge / Dev / Test Node (`solar-edge`):** Quiet laptop or mini-PC — used for silent development testing, overflow containers, or remote edge workloads.

### Secondary Persona ("Your Dad / Average Self-Hoster")
- Wants to flash 1 USB onto a blank spare PC/mini-PC, click through 4 clean screens, pick Quick-Setup Stacks (Media, Photos, Game Servers), paste 1 Cloudflare token + 1 WireGuard `.conf`, and never touch a Linux terminal.

---

## 5. Non-Functional Requirements & Engineering Budgets

| Requirement | Concrete Target | Enforcement |
| :--- | :--- | :--- |
| **`solar-hub` idle memory** | `< 60 MB` RSS | Single static Go binary, SQLite WAL, zero Node/JVM runtime on Hub. |
| **`solar-agent` idle memory** | `< 30 MB` RSS | Pure Go binary with lightweight 10s telemetry loop. |
| **Command Deck page load (LAN)** | `< 150 ms` TTI | Embedded static SvelteKit assets served directly over local HTTP/WebSocket. |
| **AI Hybrid Search latency** | `< 200 ms` p95 | Local vector index + SQLite FTS5 BM25 (no LLM in search critical path). |
| **App update rollback time** | `< 10 seconds` | Pre-update ZFS dataset snapshot (`zfs snapshot` + `zfs rollback`). |
| **Reformat recovery time** | `< 10 minutes` | Import existing ZFS pools intact + replay `solar-seed.yaml`. |
| **Zero vendor lock-in** | 100% standard formats | Standard OpenZFS pools, standard Docker Compose stacks, standard Incus VMs, standard Caddy/Cloudflare configs. |

---

## 6. UI / UX Design System Tokens (Command Deck & Custom Media UI)

Every web UI in `web/` follows a cohesive, sleek, zero-clutter dark-first design language:

- **Palette:**
  - Background Canvas: `#090D14` (deep obsidian)
  - Elevated Surface / Card: `#111827` with `1px solid #1F2A3D`
  - Hover / Interactive Surface: `#182235`
  - Primary Solar Accent: `#F59E0B` (amber/solar gold) + subtle gradient `#F59E0B → #EA580C`
  - Semantic Status: Healthy/Online `#22C55E`, Sleeping/Warning `#EAB308`, Critical/Error `#EF4444`, Info/Syncing `#38BDF8`
  - Text: Primary `#F1F5F9`, Secondary `#94A3B8`, Muted `#64748B`
- **Typography:** `Inter` (UI) + `JetBrains Mono` (paths, tokens, logs, SMART IDs).
- **UX Principles:**
  1. **Plain English over Sysadmin Jargon:** Say *"Protected Pool — survives 1 drive failure (8.0 TB usable)"* instead of *"raidz1-0 ashift=12 vdev"*, with an expandable **"Advanced Details"** toggle for power users.
  2. **Destructive Action Guardrails:** Any wipe/delete/reformat shows exact hardware identifiers (model, serial, capacity) and requires explicit confirmation.
  3. **Live Feedback Everywhere:** Long operations (ZFS scrub, ISO download, Drive Certification, AI indexing, container pull) stream real-time progress over WebSockets—never spin indefinitely like G Hub or stall silently like Zettlab.
