# 03 — Full Media Stack, Custom Jellyfin UI, Docker Architecture, Mods, Domains & Any-OS VMs

This document covers every user-facing system that turns the entire **TechHut 5-part walkthrough** (ZFS/Samba + full *arr/Jellyfin/VPN media stack + backups + wildcard SSL domains) plus moddable game servers and any-OS VMs into an effortless 1-click experience.

---

## 1. Docker Under the Hood vs. Bare-Metal ("Freeballing")

**Locked-In Architecture Decision: Managed Docker (Compose) for All Apps + Incus (KVM) for VMs + Pure Debian for Core Plumbing.**

Why we use Docker invisibly under the hood instead of installing apps bare-metal:
1. **Bulletproof Per-App VPN Kill-Switch (`Gluetun`):** In Docker, `network_mode: "service:gluetun"` traps *only* qBittorrent inside your WireGuard tunnel while Jellyfin, game servers, and your dashboard run at full LAN speed. Doing that bare-metal with Linux routing tables breaks constantly.
2. **Zero Runtime & Dependency Hell:** Radarr/Sonarr/Lidarr (.NET), Bazarr (Python), Jellyfin (custom FFmpeg), Immich (Postgres + pgvector + Redis + ML), and Minecraft (Java 8/17/21) never fight over system packages or break on `apt upgrade`.
3. **Instant Reformat Recovery (`Solar Seed`):** Every app is a declarative spec + a ZFS dataset (`appdata/<app>`), so wiping and rebuilding takes minutes instead of hours.
4. **Zero User YAML Needed:** Users never touch `docker-compose.yml` or Portainer—SolarOS generates, wires, updates, and rolls back containers automatically.

---

## 2. Our Own Clean Media Frontend (Over Jellyfin Core) & Full Auto-Wired `*arr` Stack

### Making Our Own Better Jellyfin (Without the 5-Year Trap)
Rewriting FFmpeg transcoding, hardware VA-API/NVENC pipelines, subtitle burn-in, and TV client protocols from scratch takes years. Instead:
1. **Under the Hood (Zero-Config):** SolarOS automatically deploys and tunes **Jellyfin Core**—auto-detecting Intel QuickSync / NVIDIA / AMD hardware transcoding (or delegating to your **AI PC** node), mounting `/mnt/solar/data/media`, and syncing your SolarOS accounts.
2. **What WE Build From Scratch (Our Custom Media UI):** Our own fast, sleek Netflix / Apple TV-grade web & PWA frontend talking straight to Jellyfin's open REST API—clean hero banners, Continue Watching, fast search, Skip Intro/Credits, and zero clunky Jellyfin settings menus. *(Plus every TV/phone app like Swiftfin/Infuse stays 100% compatible automatically!)*

### Full Auto-Wired Media Stack (Zero Copy-Pasting API Keys!)
Following your exact setup, toggling **"Full Media Suite"** during first-boot setup deploys and **automatically cross-wires via each app's API** so **all the user ever has to do is connect their own WireGuard VPN `.conf` and add their own indexers in Prowlarr** *(SolarOS ships zero preloaded indexers or media links—strictly clean open-source tooling)*:
- **Core Media, Frontend & Discovery:** **Jellyfin Core** *(zero-config + auto HW transcoding)*, **Fladder** *(instant clean client on Day 1 while we build our own custom Media UI over Jellyfin's REST API)*, **Seerr** *(unified request portal)*, **Messer Swipe (Swiparr)** *(Tinder-style group movie picker for your Jellyfin library)*, **Wizarr** *(1-link family invites)*, **Jellystat** *(watch stats)*.
- **Full `*arr` & Quality Automation:** **Prowlarr**, **Radarr**, **Sonarr**, **Lidarr**, **Bazarr** *(subtitles)*, **Profilarr / Recyclarr** *(auto TRaSH quality profiles)*, **Maintainerr** *(auto cleanup rules)*, optional **Audiobookshelf**.
- **Downloads & VPN Safety:** **qBittorrent** + **`qui`** *(clean Go/React modern webUI)* + **Gluetun WireGuard VPN** *(strict kill-switch + live IP-leak verification)* + **Byparr / FlareSolverr** + **Unpackerr**.
- **YouTube & Podcast Archiving:** **Pinchflat** *(watches YouTube channels/playlists via `yt-dlp` with SponsorBlock, auto-feeds straight into Jellyfin OR exposes any YouTube channel as a private podcast RSS feed)*, **MeTube** *(quick 1-link video/audio downloads)*, optional **Tube Archivist** & **Audiobookshelf** *(native podcast & audiobook server)*.
- **Physical Disc Ripping & Metadata Hygiene:** **Automatic Ripping Machine (ARM)** *(insert a DVD/Blu-ray/CD → auto-rips directly into your library)* + **Rip Cleaner** *(scrubs stray group/Amazon tags & dirty container metadata with a 1-click approval queue)*.

---

## 3. First-Boot Quick-Setup Stacks & 3-Tier Scalable Catalog

### How We Scale to 150+ Apps Without Burning Out
1. **Tier 1 — First-Boot Quick-Setup Stacks (~15–20 Core Apps):** Hand-tuned, API cross-wired, toggleable right inside the First-Boot Web Wizard so a freshly formatted machine is ready in minutes.
2. **Tier 2 — 30-Line Community YAML Catalog (`catalog/apps/*.yaml`):** Clean declarative blueprints (inspired by HexOS/CasaOS/Pelican) so adding any app or game server takes 5 minutes and scales effortlessly via GitHub PRs.
3. **Tier 3 — "Import Any Docker Compose":** Paste any `docker-compose.yml` right in the UI and SolarOS automatically wraps it with ZFS appdata snapshots, storage paths, and 1-click domain routing.

### First-Boot Quick-Setup Bundles (Toggle On When You First Open SolarOS)
| Quick-Setup Stack | Included Apps | Auto-Wired by SolarOS |
| :--- | :--- | :--- |
| **1. Full Media Stack** | **Jellyfin Core + Custom UI / Fladder**, **Seerr**, **Prowlarr / Radarr / Sonarr / Lidarr / Bazarr**, **Profilarr**, **qBittorrent + `qui` + Gluetun**, **ARM**, **Messer Swipe** | Unified `/data` hardlink tree, auto GPU transcoding, zero manual API-key pasting, VPN kill-switch leak check. |
| **2. Photos, Files & Life** | **Immich**, **Karakeep (Hoarder)** *(AI bookmarks/screenshots)*, **Paperless-ngx**, **Syncthing**, **Homebox** *(home inventory)*, **PairDrop**, **ConvertX**, **Mealie**, **Actual Budget**, **LubeLogger** | Shared ZFS datasets w/ nightly snapshots, Immich remote ML routed to your **AI PC**, chunked uploads for Cloudflare compatibility, direct hook into SolarOS AI Search. |
| **3. Gaming & Streaming** | **Moddable Game Servers** *(Pelican/Calagopus-style templates + Modrinth/CurseForge)*, **RomM** *(retro game library & emulator)*, **Wolf (Games on Whales)** *(headless Docker GPU game streaming from your AI PC to any TV/phone/laptop via Moonlight!)* | Auto-routes **Wolf** & heavy modded servers to your AI PC GPU node, ZFS world snapshots before every mod update. |
| **4. Security, SSO & Server Health** | **Pocket ID** *(Passkey-only FaceID/Windows Hello SSO across your apps!)*, **Vaultwarden**, **AdGuard Home**, **Beszel** *(lightweight multi-node cluster telemetry)*, **Scrutiny** *(drive SMART health)*, **PeaNUT** *(UPS battery safe-shutdown)*, **Uptime Kuma**, **Dozzle** | Auto-HTTPS certs, single-passkey login, local Split-DNS, PowerEdge drive & UPS safety alerts out of the box. |
| **5. Local AI Hub (AI PC Node)** | **SolarOS Hybrid AI Search**, **Ollama + Open WebUI**, **Frigate** *(optional AI camera NVR)*, **n8n** *(workflow automation)* | Auto-placed on your AI PC GPU node, accessible cleanly across the cluster and at `ai.yourdomain.com`. |

### Built-In Guided VPN Wizard (With Honest Recommendations)
SolarOS shows a clear, honest **WireGuard VPN Setup Card** during Media Suite setup:
- **Proton VPN** *(WireGuard + NAT-PMP Port Forwarding + strong privacy audit)*
- **AirVPN** *(WireGuard + static Port Forwarding — great for seeding/download speeds)*
- **Mullvad** *(Gold-standard privacy & speed — note: no port forwarding)*
- **Bring Any Custom WireGuard `.conf`**
- Drag-and-drop your `.conf` → SolarOS configures **Gluetun**, binds qBittorrent exclusively to it, and runs an automatic **IP-leak verification test**.

### Self-Adapting Updates (Zero Broken Upgrades)
```mermaid
flowchart LR
    Manifest["Versioned Git Stack Manifests"] --> Snap["1. Instant ZFS Snapshot of appdata/<app>"]
    Snap --> Migrate["2. Schema Migration Hook (adapts changed env/config keys)"]
    Migrate --> Pull["3. Pull Verified Pinned Image & Restart"]
    Pull --> Check["4. Automated Healthcheck (60s HTTP/API verify)"]
    Check -->|Pass| Live["Updated Safely"]
    Check -->|Fail| Revert["5. Auto-Rollback Image + Restore ZFS Snapshot + Notify User"]
```

---

## 4. Game Servers + 1-Click Mod Manager

Built on declarative **Pelican / Calagopus-style YAML blueprints** so every major multiplayer game deploys in a few clicks and scales effortlessly to dozens of titles:
- **Full Target Game Lineup:** **Minecraft** (Java — Vanilla/Paper/Purpur/Fabric/Forge/NeoForge + Bedrock), **Satisfactory**, **Rust**, **Palworld**, **Valheim**, **Sons of the Forest**, **Enshrouded**, **Project Zomboid**, **Hytale**, **Counter-Strike 2**, **Call of Duty 4 (CoD4x)**, **Left 4 Dead 2**, **7 Days to Die**, **ARK: Survival Evolved**, **Terraria** & **`tModLoader`**, **Factorio**, **V Rising**, **Stardew Valley**, **Subnautica (Nitrox)**, and **RomM** *(retro emulation library)*.
- **Built-In 1-Click Mod & Modpack Browser:** Direct **Modrinth**, **CurseForge**, and **Steam Workshop** search right inside SolarOS—auto-matches exact game version & loader, pulls dependencies, and takes an instant **ZFS world snapshot before restarting** so a bad mod rolls back in 1 click.
- **1-Click Shareable Game Links & Cluster Placement:** Flip remote access ON → get a clean join address (`mc.yourdomain.com`, `palworld.yourdomain.com`) with masked home IP & DDoS shielding, and choose whether to run 24/7 on your **PowerEdge** or burst heavy modpacks onto your **AI PC**.

---

## 5. "Solar Anywhere" — Free/Self-Hosted Remote Access & 1-Click Domains

Delivers **100% of HexOS Anywhere's security and simplicity**—with **zero artificial 25–100 Mbps speed paywalls** and **zero annual license fees**—using two clean built-in modes:

| Feature | HexOS Anywhere *(Paid)* | SolarOS Mode A: **1-Click Cloudflare Tunnel** *(100% Free)* | SolarOS Mode B: **Self-Hosted Solar Relay (Pangolin + WireGuard)** *(~\$0–\$4/mo VPS)* |
| :--- | :---: | :---: | :---: |
| **Zero Router Port Forwarding & Hidden Home IP** | Yes | Yes | Yes |
| **Friends / Family Need Zero VPN Client** | Yes | Yes | Yes |
| **6-Digit PIN / Password / Passkey Gate by Default** | Yes | Yes *(Cloudflare Access / Pocket ID)* | Yes *(Built-in PIN + Pocket ID Passkey + CrowdSec brute-force ban)* |
| **Country / GeoIP Blocking at the Edge** | Yes | Yes *(Auto Cloudflare WAF rule)* | Yes *(Relay-edge GeoIP drop before reaching home!)* |
| **Smart TV / Console Device Approval Queue** | Yes | Supported via session/device allowlist | **Yes — Native "Approve Device" popup for Smart TVs & media boxes!** |
| **Game Server TCP/UDP Links (`mc.yourdomain.com`)** | Yes | Paired w/ DDNS or Playit.gg | **Yes — Native masked-IP TCP & UDP forwarding + DDoS shield!** |
| **Speed Limit** | Capped at 25–100 Mbps | High (chunked Immich uploads auto-set; Split-DNS at home) | **Uncapped (1 Gbps+ / full ISP upload!)** |

```mermaid
sequenceDiagram
    participant User as User (SolarOS UI)
    participant Hub as solar-hub Daemon
    participant Edge as Cloudflare API / Self-Hosted Pangolin Relay
    participant Tunnel as Managed WireGuard / cloudflared Tunnel

    User->>Hub: Connects Cloudflare Token (Free) OR 1-Click Deploys Relay VPS
    Hub->>Edge: Creates Encrypted Outbound Tunnel (Zero Ports Opened at Home)
    User->>Hub: Flips "Anywhere" ON for Immich / Media / Minecraft
    Hub->>Edge: Pushes App Route + Auto-Creates DNS CNAME + Enables PIN & Country Filter
    Edge-->>User: Live at https://photos.yourdomain.com & mc.yourdomain.com (<10s!)
```

### Smart Built-In Protections
1. **Secure by Default (PIN / Passkey + Brute-Force Protection):** Every app exposed remotely requires a **6-digit PIN, password, or Pocket ID Passkey** out of the box, with automatic IP banning on repeated failed attempts; admin/`*arr`/qBittorrent apps default to **LAN / Tailscale-Only**.
2. **Smart TV / Console Device Approval:** When a headless device (Apple TV, Roku, Xbox, Smart TV Jellyfin client) tries to connect, SolarOS shows an instant **"Device Waiting for Approval"** notification in your dashboard—approve or block in 1 tap.
3. **Local Split-DNS & Immich Upload Fix:** At home, `*.yourdomain.com` resolves directly over gigabit LAN (bypassing external relays completely!). Remotely, Immich automatically uses `<95 MB` chunked uploads on Cloudflare Tunnels so large 4K phone videos never fail.
4. **Cross-Node Cluster Routing:** Apps running on your **AI PC** (Ollama/Open WebUI, Wolf, game servers) route seamlessly through your **PowerEdge Hub** tunnel automatically.

---

## 6. "Install Any VM You Want" Engine (Powered by Incus KVM)

Two-tier VM system so users get **both** HexOS-style 1-click automation and total freedom:

1. **Tier 1 — Curated 1-Click Catalog (Zero-Touch Auto-Install):**
   - Pre-wired automated profiles for **Bazzite, CachyOS, Fedora, Linux Mint, Ubuntu, Debian, Arch, Home Assistant OS, and Windows 11** (unattended `cloud-init`/Kickstart/Preseed/`autounattend.xml` + VirtIO drivers slipstreamed + automated post-install guest tools).
2. **Tier 2 — Bring ANY OS / ISO You Want:**
   - **Paste any `.iso` URL**, **upload any `.iso` file**, or **search the live Incus Community Image Server** (hundreds of ready-to-boot Linux distros!).
   - Smart OS auto-detection configures UEFI/Secure Boot, TPM 2.0 (for Windows 11), VirtIO storage/network, and opens the live **in-browser console** (SPICE/noVNC/RDP).
- **1-Click Smart GPU & PCIe Passthrough *(Eliminating Proxmox's PCIe Nightmare)*:**
  - **Zero GRUB / `vfio-pci` File Editing:** SolarOS automatically configures `iommu=pt` and `vfio-pci` modules during install (and shows exact plain-English BIOS instructions if VT-d / AMD-Vi isn't enabled yet).
  - **Human-Readable Hardware Cards (No Cryptic `0000:01:00.0` Hex Codes):** Automatically bundles each GPU with its companion HDMI/USB-C audio sub-functions (*"NVIDIA RTX 4070 + HDMI Audio — Isolated & Ready ✅"*) and enforces strict 4-point safety checks (IOMMU enabled, separate host GPU kept, isolated IOMMU group—never disconnects your storage HBA or NIC!).
  - **Dynamic 2-Mode GPU Switching (Shared ↔ Dedicated VM):**
    - *Shared Mode (Default):* GPU powers Jellyfin transcoding, Immich ML, Ollama, and Wolf game streaming simultaneously.
    - *Dedicated VM Mode (1-Click):* Assigning a GPU to a **Bazzite** or **Windows** VM automatically pauses conflicting containers, dynamically unbinds the host driver, binds the entire GPU group to `vfio-pci` (no reboot needed on compatible GPUs!), applies NVIDIA anti-Error-43 & AMD reset-bug workarounds automatically—and can **auto-reclaim the GPU back to the host for Ollama/Jellyfin the moment the VM shuts down!**
  - **Full USB Controller Passthrough:** 1-click toggle to attach a whole USB controller directly to a VM so a physical monitor, keyboard, and mouse plugged into the server work natively (or stream remotely via **Sunshine + Moonlight**).

---

## 7. Encrypted Buddy Backup & Granular Restore *(Folder OR Whole Server)*

Inspired directly by HexOS Buddy Backup—100% free, zero-knowledge, and built for real-world disaster recovery:
- **Zero-Knowledge Encrypted by Default:** Every backup folder is **client-side AES-256 encrypted** (ZFS raw encrypted send/receive or Restic) *before* leaving your machine. Your buddy hosts your encrypted vault (and you host theirs with mutual storage quotas), and neither person can ever read the other's data.
- **Zero-Port-Forwarding Mesh:** Connects peer-to-peer over an outbound encrypted **WireGuard / Tailscale / NetBird** tunnel (`solar0`)—works behind any router or CGNAT.
- **Smart Bandwidth Controls:** Choose **Full Speed**, **Smart Mode** (throttles automatically when you're gaming or streaming), or a **Custom Mbps cap**, plus flexible nightly/weekly retention schedules.
- **Non-Destructive Single-Folder Restore:** Restoring a folder from any point in time **always restores it as a brand-new timestamped folder** (e.g., `Photos (Restored 2026-12-30)`)—it *never* silently overwrites your live data!
- **Whole-Server Disaster Recovery + Emergency Recovery Kit:** SolarOS generates a printable/downloadable **Emergency Recovery Kit** (encryption recovery key + latest **Solar Seed**). If your whole server dies, boot SolarOS on new hardware, link to your buddy's server, enter your key, and restore **every folder, app, game world, and setting automatically**.
