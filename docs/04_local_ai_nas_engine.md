# 04 — SolarOS Clustered Local AI NAS Engine

Because **SolarOS is natively clustered**, you unlock something neither Zettlab, UGREEN, nor HexOS can touch: **separating massive cheap storage (your Dell PowerEdge) from dedicated GPU compute (your upcoming AI PC)** while presenting them as **one unified local AI brain**.

---

## 1. Core Design Principle: Deterministic Search First, LLM Second

The LTT AI NAS video revealed why both UGREEN's \$6,000 box and DIY TrueNAS builds stumbled: they asked small LLMs to perform fragile tool calls just to find files.

**SolarOS splits the job cleanly into two layers:**
1. **Layer 1 — Deterministic Hybrid Search (Always Fast, Zero Hallucinations):** Dedicated lightweight embedding models (SigLIP/CLIP for images & video frames + OCR/PDF text embeddings + BM25 keyword index). Instant `<200 ms` search across your whole NAS—never hallucinates file paths.
2. **Layer 2 — Grounded Local LLM Assistant (Runs on Your AI PC Node):** Ollama / `llama.cpp` receives *only verified snippets & metadata* returned by Layer 1 to summarize documents, answer family questions, or suggest folder cleanups with clickable file citations.

---

## 2. Cluster-Native AI Pipeline

```mermaid
flowchart TD
    Storage["Storage Node: Dell PowerEdge (Opt-In Read-Only Mounts: /photos, /documents, /media)"] --> Watcher["Real-Time Watcher (inotify + Reconciliation Scanner)"]
    Watcher --> Queue["SQLite Job Queue (Pending / Active / Failed / Done)"]

    Queue --> Dispatch{"AI PC Node Online?"}
    Dispatch -->|Yes: High-Speed GPU| AIPC["AI PC Node (Solar AI Worker: GPU Embeddings + OCR + Whisper + Ollama)"]
    Dispatch -->|No / Sleeping| Fallback["Storage Node Local Fallback (Low-Priority CPU/iGPU Incremental Queue)"]

    AIPC --> Extract["Embeddings + OCR Text + Keyframe Vectors"]
    Fallback --> Extract

    Extract --> Index["Unified Index on Storage Node (Qdrant or sqlite-vec + SQLite FTS5)"]
    Index --> Search["SolarOS Command Deck Universal Search Bar"]
    Index -.->|Grounded RAG Context| Chat["Optional Local AI Assistant Tab (Powered by AI PC Ollama)"]
```

---

## 3. Fixing Every Flaw From Zettlab, UGREEN & HexOS

| Competitor Failure | SolarOS Architecture Fix |
| :--- | :--- |
| **Zettlab's Silent Failures & Missing Force Re-Index:** Stuck thinking the server is "too busy" with no override button. | **Live Transparent Queue UI:** Per-share counters (`42,190 / 45,000 indexed`, `12 failed`), exact per-file error reasons, an explicit **"Run Now (Ignore Idle Limit)"** button, and 1-click **"Force Re-Index / Retry Failed."** |
| **HexOS Container Isolation:** Containerized AI apps can't natively see NAS-wide shares. | **First-Class Host Indexer:** Each NAS share has a single **AI Index: ON / OFF** toggle in SolarOS Storage settings (read-only mount; sensitive private folders stay strictly OFF unless opted in). |
| **Weeks of Slow Indexing on Weak NAS Hardware:** Zettlab's 6-TOPS NPU took weeks for 1.5 TB. | **Automatic Cluster GPU Acceleration:** The moment your **AI PC** wakes up on LAN, it automatically drains the Storage Node's indexing queue at **50×–100× speed**, then hands tiny daily incremental updates back when it sleeps! |
| **Duplicating Immich's Photo AI Work:** Rebuilding face clustering & photo tagging from scratch wastes time. | **Native Immich Federation:** When Immich is installed, SolarOS automatically routes Immich's Remote Machine Learning jobs to your **AI PC** node and merges Immich photo search right into SolarOS's universal search bar! |

---

## 4. Everyday Capabilities

1. **Natural-Language Photo & Video Search:** Search *"Christmas tree"*, *"beach sunset"*, *"dog in the snow"*, or *"car dashboard warning light"* across photos and sampled video keyframes.
2. **Instant Inside-Document Search:** Search *"router admin password"*, *"warranty expiration"*, or *"lease parking rules"* across PDFs, Word docs, Markdown notes, and OCR-scanned receipts—jumping straight to the matching page/snippet.
3. **Smart Duplicate & Clutter Finder:** Perceptual image hashing + SHA-256 + near-duplicate vector clustering surfaces redundant copies and messy download dumps—showing reclaimable gigabytes in a safe **Manual Review Queue** (never auto-deletes files!).
4. **Private Local AI Hub (On Your AI PC Node):** Auto-hosts **Ollama + Open WebUI** reachable cleanly at `ai.yourdomain.com` (or Tailscale-only) so your laptop, phone, and family devices can all tap into your AI PC's GPU privately with zero monthly fees.

> [!CAUTION]
> **100% Local Privacy Guarantee:** Every embedding, OCR pass, transcription, and LLM query runs strictly inside your private SolarOS cluster (LAN / private WireGuard mesh). Zero external cloud AI calls and zero subscription lock-in.
