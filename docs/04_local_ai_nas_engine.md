# 04 — SolarOS Clustered Local AI NAS Engine (Technical Spec)

> **Core Invariant:** Finding files MUST be **100% deterministic hybrid search** (vector similarity + BM25 keyword search + Immich federation, `<200 ms`, zero hallucinations). Optional local LLMs on your **AI PC** sit strictly *on top* as a grounded RAG layer—never in the critical path of locating a file.

---

## 1. Architecture Overview (Storage Hub + AI PC HIVE Offload)

```mermaid
flowchart TD
    Shares["Opt-In Hub Shares (Read-Only Mounts: /photos, /documents, /media)"] --> Watcher["Host File Watcher (inotify + Reconciliation Cron)"]
    Watcher --> Queue["SQLite Job Queue (ai_files + ai_jobs on Hub)"]

    Queue --> LeaseAPI["HIVE Batch Lease API (POST /api/v1/ai/hive/claim)"]
    LeaseAPI -->|AI PC Online & Not Gaming| HivePC["Solar HIVE Worker on AI PC (CUDA / ROCm / DirectML GPU)"]
    LeaseAPI -->|AI PC Asleep| LocalNAS["Low-Priority Local Hub Worker (CPU / Intel OpenVINO)"]

    HivePC --> Vectors["Embeddings + OCR Text + Keyframes + Perceptual Hash"]
    LocalNAS --> Vectors

    Vectors --> Index["Qdrant / sqlite-vec + SQLite FTS5 (BM25)"]
    Immich["Immich Local API (Photos/Faces)"] --> RRF["Reciprocal Rank Fusion (RRF) Search Engine"]
    Index --> RRF
    RRF --> UI["Command Deck Universal Search Bar (<200 ms)"]
    RRF -.->|Top-K Verified Chunks Only| Ollama["Optional Ollama RAG Chat (On AI PC Node)"]
```

---

## 2. Database Schema (`ai-engine/indexer/schema.sql`)

```sql
CREATE TABLE IF NOT EXISTS ai_shares (
  share_id TEXT PRIMARY KEY,
  root_path TEXT NOT NULL,
  enabled BOOLEAN NOT NULL DEFAULT 0,
  ignore_idle_throttle BOOLEAN NOT NULL DEFAULT 0,
  last_full_scan_at DATETIME
);

CREATE TABLE IF NOT EXISTS ai_files (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  share_id TEXT NOT NULL REFERENCES ai_shares(share_id),
  rel_path TEXT NOT NULL,
  abs_path TEXT UNIQUE NOT NULL,
  modality TEXT NOT NULL,          -- image | video | document | audio
  size_bytes INTEGER NOT NULL,
  mtime_ns INTEGER NOT NULL,
  sha256 TEXT,
  phash TEXT,                      -- Perceptual hash for near-duplicate photo/video detection
  status TEXT NOT NULL,            -- pending | leased | indexed | failed | skipped
  error_message TEXT,              -- Exact user-visible failure reason (e.g. 'password-protected PDF')
  extracted_text TEXT,             -- OCR / PDF / transcript text synced to FTS5
  indexed_at DATETIME
);

CREATE VIRTUAL TABLE IF NOT EXISTS ai_files_fts USING fts5(
  rel_path, extracted_text, content='ai_files', content_rowid='id'
);

CREATE TABLE IF NOT EXISTS ai_jobs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  file_id INTEGER NOT NULL REFERENCES ai_files(id) ON DELETE CASCADE,
  priority INTEGER NOT NULL DEFAULT 5, -- 1=metadata/docs, 3=photos, 5=video keyframes
  leased_by TEXT,                      -- worker_id ('local-hub' or 'hive-ai-pc')
  lease_expires_at DATETIME,           -- auto re-queued after 120s if worker sleeps/disconnects!
  attempts INTEGER NOT NULL DEFAULT 0
);
```

---

## 3. FastAPI Service Contract (`ai-engine/indexer/`, Port `7075` Internal)

| Endpoint | Purpose |
| :--- | :--- |
| `GET /api/v1/ai/status` | Per-share live counts (`total`, `indexed`, `pending`, `failed`), active workers (`local` vs `hive-ai-pc`), throughput (`files/min`), and throttle state. |
| `GET /api/v1/ai/failures` | Paginated list of failed files with exact `error_message` (fixes Zettlab's silent failures!). |
| `POST /api/v1/ai/scan` | Trigger immediate incremental scan on a share (`{share_id}`). |
| `POST /api/v1/ai/force-reindex` | Explicit **"Force Re-Index"** (`{share_id, ignore_idle: true, clear_existing: bool}`). |
| `POST /api/v1/ai/retry-failed` | Re-queue every `status='failed'` file immediately. |
| `POST /api/v1/ai/search` | Deterministic hybrid search (`{query, modalities, share_ids, date_from, date_to, limit}`) → returns ranked results with file path, thumbnail URL, matched OCR/text snippet, and score in `<200 ms`. |
| `POST /api/v1/ai/ask` | Optional grounded RAG chat (`{question, share_ids}`) → retrieves top-K chunks via `/search`, sends strictly grounded context to Ollama, returns answer + clickable file citations. |
| `GET /api/v1/ai/duplicates` | Lists exact (`sha256`) and near-duplicate (`phash` / cosine `> 0.96`) clusters + reclaimable GB. **Manual review only — never auto-deletes.** |
| `POST /api/v1/ai/hive/claim` | HIVE worker leases up to `N` pending jobs (`lease_ttl = 120s`) + downloads lightweight thumbnails/keyframes/text payloads over LAN. |
| `POST /api/v1/ai/hive/submit` | HIVE worker submits computed float32 embeddings, OCR text, and `phash` back to Hub index. |

---

## 4. Exact Model Roster & Extraction Pipelines

| Modality | Extraction Pipeline | Recommended Local Models (ONNX / OpenVINO / CUDA) |
| :--- | :--- | :--- |
| **Images** | EXIF metadata + 64-bit perceptual hash + Vision embedding | `google/siglip-base-patch16-384` (or `ViT-B-16-SigLIP` ONNX quantized) — zero-shot text↔image search |
| **Videos** | Scene-change / interval keyframe sampler (`ffmpeg` 1 frame per 5–10s, max 60 frames/clip) → Vision embeddings + optional audio speech transcript | SigLIP keyframes + `faster-whisper` (`small.en` / `distil-small.en` when GPU/HIVE present) |
| **Documents & Scans** | Native text (`pypdf`/`python-docx`) + fallback OCR on scanned PDFs/images → chunked (512 tokens, 64 overlap) → Text embeddings + FTS5 | `RapidOCR` (ONNX, fast on CPU/GPU) + `BAAI/bge-small-en-v1.5` (384-dim) or `nomic-embed-text-v1.5` |
| **Immich Photos** | **Zero double-indexing:** Query Immich's native `/api/search/smart` API directly when Immich is installed, and auto-point Immich's Remote ML container at your **AI PC** node! | Immich native ML (`ViT-B-32` / `ViT-SO400M` on AI PC) |
| **Optional RAG Chat LLM** | Grounded strictly in verified top-K retrieved file chunks | 8 GB VRAM: `qwen2.5:7b` / `llama3.2:8b` · 16 GB+ VRAM: `qwen2.5:14b` (via Ollama on AI PC) |

---

## 5. Deterministic Hybrid Search Fusion (Reciprocal Rank Fusion)

For every user query `q`:
1. Run **3 retrieval legs in parallel** (timeout `150 ms` each):
   - **Leg A (BM25 Full-Text):** SQLite FTS5 query across filenames & OCR/document text.
   - **Leg B (Dense Vector Search):** Embed `q` with SigLIP (for image/video collection) and BGE/Nomic (for document chunks) → cosine top-50 from Qdrant / `sqlite-vec`.
   - **Leg C (Immich Federation):** If Immich is enabled, call `POST /api/search/smart` with `q`.
2. Merge via **Reciprocal Rank Fusion (RRF)**:
   $$\text{RRF}(d) = \sum_{r \in \{A, B, C\}} \frac{w_r}{60 + \text{rank}_r(d)}$$
3. Return deduplicated results with highlighted snippets and instant preview thumbnails.

---

## 6. Solar HIVE Offload Worker (`ai-engine/hive-worker/`)

A tiny standalone agent for **Linux (AI PC node)**, **Windows (gaming PC)**, and **macOS**:
- Connects to Hub via pairing code over LAN / WireGuard mesh.
- **Smart Auto-Pause While Gaming (Windows/Linux):** Checks active GPU utilization (`> 35%` from non-HIVE processes) or known game fullscreen processes → pauses batch leasing cleanly within 2 seconds so it **never drops a single FPS while you're gaming**!
- **Crash/Sleep Resilience:** Every batch lease expires after `120s`; if you close your laptop or turn off your AI PC mid-indexing, unclaimed jobs seamlessly return to the Hub queue without corrupting a single row.
- **Smart Indexing Priority:** Always indexes filenames & lightweight docs first (`priority=1`, ready in minutes), then photos (`priority=3`), then heavy video keyframes (`priority=5`)—so search becomes useful almost immediately!
