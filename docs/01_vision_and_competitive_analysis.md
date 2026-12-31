# 01 — SolarOS Vision, Feasibility Check & Competitive Analysis

> **Project Name:** **SolarOS** *(Project Solar)*  
> **One-Line Pitch:** A free, open-source, reformat-proof **Home Server & Multi-Device Cluster Platform** built on **Debian + OpenZFS + Incus + Docker**—uniting your storage server, AI PC, and laptops under one sleek dashboard with 1-click curated stacks (full automated Jellyfin/*arr/VPN setup), our own clean custom Jellyfin UI, moddable game servers, any-OS VM deployment, 1-click custom domains + wildcard SSL, encrypted Buddy Backup, and native local AI file search.

---

## 1. The Honest Reality Check: "On a Scale of 1 to 10, How Bad of an Idea Is This?"

| Approach | "Bad Idea" Score (1 = Smart, 10 = Graveyard) | Why |
| :--- | :---: | :--- |
| **Writing an OS kernel, filesystem, & media transcoder from scratch** | **9.5 / 10** | Guaranteed project graveyard. Rebuilding Linux storage drivers, KVM, and FFmpeg video transcoding from zero takes huge teams years. |
| **Building SolarOS as a Unified Control Plane + Unattended Debian ISO + Custom Frontends** *(wrapping Debian, OpenZFS, Incus, Docker, and Jellyfin's open engine)* | **4 / 10** *(Ambitious, fun, and totally finishable if phase-gated!)* | You stand on rock-solid open-source engines (Debian, OpenZFS, Incus, Caddy, Tailscale, Jellyfin Core) and build the exact parts that suck today: **setup friction, multi-device clustering, ugly UIs, broken updates, moddable game servers, domain wiring, and local AI search.** |

> [!IMPORTANT]
> **Why Switching from Proxmox to Pure Debian + Incus Was the Right Call:**  
> Proxmox clustering expects 3+ always-on identical enterprise nodes (Corosync quorum breaks if a laptop or AI PC goes to sleep!). Building SolarOS on **Debian + Incus + our own lightweight Cluster Agent** means your **Dell PowerEdge** (Storage Core), upcoming **AI PC** (GPU Compute Node), and **Laptop** (Edge/Test Node) can join one unified dashboard cleanly—and compute nodes can sleep, reboot, or be reformatted without taking your cluster down!

---

## 2. Competitive Landscape Teardown

| Platform | Strengths | Why SolarOS Beats It for Your Setup | Pricing |
| :--- | :--- | :--- | :--- |
| **HexOS** *(on TrueNAS SCALE)* | Gorgeous Command Deck UI, guided ZFS pools, 1-click Apps, Arcade, VM Catalog, Buddy Backup, HexOS Anywhere. | Closed-source & paid (Personal capped at **4 drives** for \$39/yr; Home \$99/yr; Lifetime \$299 + \$29/yr extra for Anywhere). Single-server mindset (no seamless heterogeneous Storage + AI PC cluster), containerized AI is isolated from NAS shares, no custom Jellyfin UI. | \$39–\$249/yr or \$299 lifetime |
| **Proxmox VE** | Strong KVM/LXC virtualization and ZFS. | Horrible legacy UI and clunky installer; zero consumer NAS/SMB/App Store UX; rigid 3-node quorum clustering hates mixed PCs/laptops that power off. | Free (AGPL) + nag popup |
| **Unraid** | Clean UI, easy mixed-size drives, large app community. | Paid license; not built around multi-node heterogeneous clustering or modern VM catalog automation; ZFS is secondary. | Paid subscription / lifetime |
| **TrueNAS SCALE** | Enterprise OpenZFS & SMB/NFS storage. | Complex enterprise UI; appliance lock-in; weaker VM & multi-device compute clustering story. | Free (Open Source) |
| **XCP-ng** | Solid enterprise Xen hypervisor (Xen Orchestra UI). | Built for corporate data centers—not home media, AI NAS, or moddable game servers. | Free (XO Pro paid) |
| **Stock Jellyfin** | Amazing open-source media backend, free HW transcoding, huge client ecosystem. | Clunky default UI, painful folder/permission/transcoding setup, annoying metadata mismatches on local rips. | Free (Open Source) |

---

## 3. Teardown of the LTT AI NAS Video (Zettlab & UGREEN)

Linus Tech Tips' teardown of **Zettlab's AI NAS D4** (\$1.34M Kickstarter, ~\$550 entry box) and **UGREEN's AI NAS** (up to \$6,000) proves massive demand for private, subscription-free semantic search—while showing the exact pitfalls SolarOS will avoid:

| Failure Shown in the Video & Comments | How SolarOS Solves It Natively |
| :--- | :--- |
| **Zettlab took weeks to index 1.5 TB** on a weak 6-TOPS NPU, silently missed files, had **no "Force Re-Index" button**, and refused to run when it thought it was "too busy." | **Cluster-Native Offloading + Transparent Controls:** Your upcoming **AI PC** joins the SolarOS cluster and blitzes through terabytes in hours (not weeks), while every share displays live job counts, error logs, a pause/resume switch, and a **Force Re-Index / Retry Failed** button. |
| **UGREEN disabled AI by default** and its LLM file-search agent broke tool calls while Knowledge Base worked; LTT's DIY TrueNAS + Intel Arc A380 also hallucinated tool calls. | **Deterministic Hybrid Search First:** CLIP/SigLIP vision embeddings + OCR/PDF text embeddings + BM25 full-text search handle finding files with zero hallucinations. Optional local LLMs on your AI PC node sit *on top* for Q&A and summaries—never required just to locate a file. |
| **HexOS's AI apps are container-isolated** from NAS storage volumes, blocking true NAS-wide search. | **First-Class Host-Level Indexing:** `solar-ai` mounts opt-in shares directly (read-only) across the storage node and coordinates indexing across the cluster. |
| **Commenters highlighted Immich + multi-machine "HIVE" indexing** (a user indexed 35 TB across a Mac, ROG Ally, and NAS!). | **Native Immich Federation + Solar HIVE Mode:** Bundle Immich for photos, unify search across photos + documents + videos in one bar, and let *any* idle cluster node or Windows/Mac PC lend its GPU to indexing automatically. |

---

## 4. The Six Core Pillars of SolarOS

1. **Multi-Device "Solar System" Clustering:** Connect your **Dell PowerEdge** (Storage Core), **AI PC** (GPU/LLM/Transcode Node), and **Laptop/Mini-PCs** into **one unified dashboard** with a single pairing code—zero Proxmox quorum fragility.
2. **Reformat-Proof Setup ("Solar Seed"):** Because you constantly wipe and rebuild machines, your entire config (apps, folders, VPN settings, domains, game servers, cluster layout) exports as an encrypted **Solar Seed** so a fresh machine rebuilds itself automatically in minutes.
3. **Zero-Pain Storage, Curated Stacks & VPN Wizard:** Auto-detects drives, builds ZFS RAID (or mixed-drive FlexPool), sets up atomic hardlink folders, wires **qBittorrent + WireGuard VPN kill-switch** (with honest VPN recommendations), and auto-adapts to container updates with instant ZFS rollbacks.
4. **Our Own Clean Media Frontend (Over Jellyfin Core):** Runs **Jellyfin's proven open-source engine** zero-config under the hood while giving you our **own sleek, modern Netflix/Apple TV-grade web UI** + deterministic **DVD/Blu-ray Rip Cleaner** that scrubs messy release-group/Amazon tags.
5. **Moddable Game Servers & "Install Any VM" Catalog:** Deploy Minecraft, Palworld, Valheim, etc. with a built-in **Modrinth/CurseForge/Workshop Mod Browser**—plus 1-click curated VMs (**Bazzite, CachyOS, Fedora, Linux Mint, Windows**) or **any custom ISO/URL** via Incus.
6. **60-Second Custom Domains, Free Remote Access & Encrypted Buddy Backup:** Connect your own domain (`watch.yourdomain.com`, `mc.yourdomain.com`) with automatic SSL and zero router port-forwarding, plus zero-knowledge peer-to-peer encrypted backups with friends/family.
