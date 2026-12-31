"""SolarOS Local AI NAS Engine — Deterministic Hybrid Search (BM25 + Dense Vector RRF),
Per-Share Opt-In Indexing, Force Re-Index / Retry Failed, Duplicate Detection, and HIVE Batch Leasing.
"""

from __future__ import annotations

import hashlib
import json
import math
import os
import sqlite3
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Iterable

SCHEMA_SQL = """
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS ai_shares (
  share_id TEXT PRIMARY KEY,
  root_path TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  ignore_idle_throttle INTEGER NOT NULL DEFAULT 0,
  last_full_scan_at REAL
);

CREATE TABLE IF NOT EXISTS ai_files (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  share_id TEXT NOT NULL REFERENCES ai_shares(share_id) ON DELETE CASCADE,
  rel_path TEXT NOT NULL,
  abs_path TEXT UNIQUE NOT NULL,
  modality TEXT NOT NULL,
  size_bytes INTEGER NOT NULL,
  mtime_ns INTEGER NOT NULL,
  sha256 TEXT,
  phash TEXT,
  status TEXT NOT NULL DEFAULT 'pending',
  error_message TEXT,
  extracted_text TEXT DEFAULT '',
  embedding_json TEXT,
  indexed_at REAL
);

CREATE VIRTUAL TABLE IF NOT EXISTS ai_files_fts USING fts5(
  rel_path, extracted_text, content='ai_files', content_rowid='id'
);

CREATE TRIGGER IF NOT EXISTS ai_files_ai AFTER INSERT ON ai_files BEGIN
  INSERT INTO ai_files_fts(rowid, rel_path, extracted_text) VALUES (new.id, new.rel_path, new.extracted_text);
END;

CREATE TRIGGER IF NOT EXISTS ai_files_au AFTER UPDATE ON ai_files BEGIN
  INSERT INTO ai_files_fts(ai_files_fts, rowid, rel_path, extracted_text) VALUES('delete', old.id, old.rel_path, old.extracted_text);
  INSERT INTO ai_files_fts(rowid, rel_path, extracted_text) VALUES (new.id, new.rel_path, new.extracted_text);
END;

CREATE TRIGGER IF NOT EXISTS ai_files_ad AFTER DELETE ON ai_files BEGIN
  INSERT INTO ai_files_fts(ai_files_fts, rowid, rel_path, extracted_text) VALUES('delete', old.id, old.rel_path, old.extracted_text);
END;

CREATE TABLE IF NOT EXISTS ai_jobs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  file_id INTEGER UNIQUE NOT NULL REFERENCES ai_files(id) ON DELETE CASCADE,
  priority INTEGER NOT NULL DEFAULT 5,
  leased_by TEXT,
  lease_expires_at REAL,
  attempts INTEGER NOT NULL DEFAULT 0
);
"""

IMAGE_EXTS = {".jpg", ".jpeg", ".png", ".webp", ".heic", ".gif", ".bmp"}
VIDEO_EXTS = {".mp4", ".mkv", ".mov", ".avi", ".webm"}
DOC_EXTS = {".pdf", ".txt", ".md", ".docx", ".csv", ".json", ".log"}
AUDIO_EXTS = {".mp3", ".wav", ".flac", ".m4a", ".ogg"}


def detect_modality(path: Path) -> tuple[str, int]:
    ext = path.suffix.lower()
    if ext in DOC_EXTS:
        return "document", 1  # Highest priority: fast text/docs indexed first!
    if ext in IMAGE_EXTS:
        return "image", 3
    if ext in AUDIO_EXTS:
        return "audio", 4
    if ext in VIDEO_EXTS:
        return "video", 5
    return "document", 5


def light_text_embedding(text: str, dims: int = 64) -> list[float]:
    """Deterministic zero-dependency fallback embedding (feature-hashing unit vector)
    used when GPU/ONNX SigLIP or BGE models are not mounted (e.g., CI or minimal CPU nodes).
    """
    vec = [0.0] * dims
    tokens = [t.strip(".,!?;:\"'()[]{}").lower() for t in text.split() if len(t) > 1]
    if not tokens:
        return vec
    for tok in tokens:
        h = int(hashlib.blake2b(tok.encode("utf-8"), digest_size=8).hexdigest(), 16)
        idx = h % dims
        sign = 1.0 if ((h >> 8) & 1) == 0 else -1.0
        vec[idx] += sign
    norm = math.sqrt(sum(v * v for v in vec)) or 1.0
    return [v / norm for v in vec]


def cosine_similarity(a: list[float], b: list[float]) -> float:
    if not a or not b or len(a) != len(b):
        return 0.0
    dot = sum(x * y for x, y in zip(a, b))
    na = math.sqrt(sum(x * x for x in a))
    nb = math.sqrt(sum(y * y for y in b))
    if na == 0.0 or nb == 0.0:
        return 0.0
    return dot / (na * nb)


@dataclass
class SearchHit:
    file_id: int
    share_id: str
    rel_path: str
    abs_path: str
    modality: str
    score: float
    snippet: str


class SolarAIEngine:
    def __init__(self, db_path: str = ":memory:"):
        self.db_path = db_path
        self.conn = sqlite3.connect(db_path, check_same_thread=False)
        self.conn.row_factory = sqlite3.Row
        self.conn.executescript(SCHEMA_SQL)
        self.conn.commit()

    def close(self) -> None:
        self.conn.close()

    def configure_share(self, share_id: str, root_path: str, enabled: bool = True, ignore_idle: bool = False) -> None:
        self.conn.execute(
            """
            INSERT INTO ai_shares (share_id, root_path, enabled, ignore_idle_throttle)
            VALUES (?, ?, ?, ?)
            ON CONFLICT(share_id) DO UPDATE SET
              root_path=excluded.root_path,
              enabled=excluded.enabled,
              ignore_idle_throttle=excluded.ignore_idle_throttle
            """,
            (share_id, str(root_path), int(enabled), int(ignore_idle)),
        )
        self.conn.commit()

    def scan_share(self, share_id: str, force: bool = False) -> int:
        row = self.conn.execute("SELECT * FROM ai_shares WHERE share_id = ?", (share_id,)).fetchone()
        if not row or not row["enabled"]:
            return 0
        root = Path(row["root_path"])
        if not root.exists():
            return 0

        queued = 0
        for p in root.rglob("*"):
            if not p.is_file():
                continue
            stat = p.stat()
            abs_path = str(p.resolve())
            rel_path = str(p.relative_to(root)).replace("\\", "/")
            modality, prio = detect_modality(p)

            existing = self.conn.execute(
                "SELECT id, mtime_ns, status FROM ai_files WHERE abs_path = ?", (abs_path,)
            ).fetchone()
            if existing and not force and existing["mtime_ns"] == stat.st_mtime_ns and existing["status"] == "indexed":
                continue

            if existing:
                file_id = existing["id"]
                self.conn.execute(
                    "UPDATE ai_files SET size_bytes=?, mtime_ns=?, status='pending', error_message=NULL WHERE id=?",
                    (stat.st_size, stat.st_mtime_ns, file_id),
                )
            else:
                cur = self.conn.execute(
                    """
                    INSERT INTO ai_files (share_id, rel_path, abs_path, modality, size_bytes, mtime_ns, status)
                    VALUES (?, ?, ?, ?, ?, ?, 'pending')
                    """,
                    (share_id, rel_path, abs_path, modality, stat.st_size, stat.st_mtime_ns),
                )
                file_id = int(cur.lastrowid)

            self.conn.execute(
                """
                INSERT INTO ai_jobs (file_id, priority, leased_by, lease_expires_at)
                VALUES (?, ?, NULL, NULL)
                ON CONFLICT(file_id) DO UPDATE SET
                  priority=excluded.priority, leased_by=NULL, lease_expires_at=NULL
                """,
                (file_id, prio),
            )
            queued += 1

        self.conn.execute("UPDATE ai_shares SET last_full_scan_at = ? WHERE share_id = ?", (time.time(), share_id))
        self.conn.commit()
        return queued

    def force_reindex(self, share_id: str) -> int:
        self.conn.execute("UPDATE ai_shares SET ignore_idle_throttle = 1 WHERE share_id = ?", (share_id,))
        self.conn.commit()
        return self.scan_share(share_id, force=True)

    def retry_failed(self) -> int:
        rows = self.conn.execute("SELECT id, abs_path FROM ai_files WHERE status = 'failed'").fetchall()
        for r in rows:
            _, prio = detect_modality(Path(r["abs_path"]))
            self.conn.execute("UPDATE ai_files SET status = 'pending', error_message = NULL WHERE id = ?", (r["id"],))
            self.conn.execute(
                """
                INSERT INTO ai_jobs (file_id, priority, leased_by, lease_expires_at)
                VALUES (?, ?, NULL, NULL)
                ON CONFLICT(file_id) DO UPDATE SET leased_by=NULL, lease_expires_at=NULL
                """,
                (r["id"], prio),
            )
        self.conn.commit()
        return len(rows)

    def claim_hive_batch(self, worker_id: str, limit: int = 16, lease_ttl_s: float = 120.0) -> list[dict[str, Any]]:
        """Leases pending or expired-lease jobs to an AI PC / local worker (resilient if PC sleeps)."""
        now = time.time()
        rows = self.conn.execute(
            """
            SELECT j.id AS job_id, j.file_id, f.abs_path, f.rel_path, f.modality
            FROM ai_jobs j
            JOIN ai_files f ON f.id = j.file_id
            WHERE j.leased_by IS NULL OR j.lease_expires_at < ?
            ORDER BY j.priority ASC, j.id ASC
            LIMIT ?
            """,
            (now, limit),
        ).fetchall()
        claimed: list[dict[str, Any]] = []
        expires = now + lease_ttl_s
        for r in rows:
            self.conn.execute(
                "UPDATE ai_jobs SET leased_by=?, lease_expires_at=?, attempts=attempts+1 WHERE id=?",
                (worker_id, expires, r["job_id"]),
            )
            self.conn.execute("UPDATE ai_files SET status='leased' WHERE id=?", (r["file_id"],))
            claimed.append(dict(r))
        self.conn.commit()
        return claimed

    def submit_result(
        self,
        file_id: int,
        extracted_text: str,
        embedding: list[float],
        sha256: str = "",
        phash: str = "",
        error: str | None = None,
    ) -> None:
        if error:
            self.conn.execute(
                "UPDATE ai_files SET status='failed', error_message=? WHERE id=?",
                (error, file_id),
            )
        else:
            self.conn.execute(
                """
                UPDATE ai_files
                SET status='indexed', error_message=NULL, extracted_text=?, embedding_json=?,
                    sha256=?, phash=?, indexed_at=?
                WHERE id=?
                """,
                (extracted_text, json.dumps(embedding), sha256, phash, time.time(), file_id),
            )
        self.conn.execute("DELETE FROM ai_jobs WHERE file_id=?", (file_id,))
        self.conn.commit()

    def process_local_batch(self, worker_id: str = "local-hub", limit: int = 32) -> int:
        batch = self.claim_hive_batch(worker_id=worker_id, limit=limit)
        for job in batch:
            p = Path(job["abs_path"])
            try:
                raw = p.read_bytes()
                digest = hashlib.sha256(raw).hexdigest()
                if job["modality"] == "document":
                    text = raw.decode("utf-8", errors="ignore")[:50_000]
                else:
                    text = p.stem.replace("_", " ").replace("-", " ")
                emb = light_text_embedding(job["rel_path"] + " " + text)
                self.submit_result(job["file_id"], text, emb, sha256=digest)
            except Exception as exc:
                self.submit_result(job["file_id"], "", [], error=str(exc))
        return len(batch)

    def hybrid_search(
        self,
        query: str,
        limit: int = 20,
        immich_hits: Iterable[dict[str, Any]] = (),
    ) -> list[SearchHit]:
        """Deterministic Reciprocal Rank Fusion (RRF) over SQLite FTS5 BM25 + dense vector cosine + Immich."""
        k = 60.0
        scores: dict[int, float] = {}
        rows_by_id: dict[int, sqlite3.Row] = {}

        # Leg A: BM25 full-text search
        safe_q = " ".join(w for w in query.replace('"', "").split() if w)
        if safe_q:
            fts_rows = self.conn.execute(
                """
                SELECT f.*
                FROM ai_files_fts fts
                JOIN ai_files f ON f.id = fts.rowid
                WHERE ai_files_fts MATCH ? AND f.status = 'indexed'
                ORDER BY bm25(ai_files_fts)
                LIMIT 50
                """,
                (safe_q,),
            ).fetchall()
            for rank, r in enumerate(fts_rows, start=1):
                fid = int(r["id"])
                rows_by_id[fid] = r
                scores[fid] = scores.get(fid, 0.0) + 1.0 / (k + rank)

        # Leg B: Dense vector cosine similarity
        q_emb = light_text_embedding(query)
        vec_candidates: list[tuple[float, sqlite3.Row]] = []
        for r in self.conn.execute("SELECT * FROM ai_files WHERE status='indexed' AND embedding_json IS NOT NULL"):
            emb = json.loads(r["embedding_json"])
            sim = cosine_similarity(q_emb, emb)
            if sim > 0.05:
                vec_candidates.append((sim, r))
        vec_candidates.sort(key=lambda pair: pair[0], reverse=True)
        for rank, (_, r) in enumerate(vec_candidates[:50], start=1):
            fid = int(r["id"])
            rows_by_id[fid] = r
            scores[fid] = scores.get(fid, 0.0) + 1.0 / (k + rank)

        ranked_ids = sorted(scores.keys(), key=lambda fid: scores[fid], reverse=True)[:limit]
        results = [
            SearchHit(
                file_id=fid,
                share_id=rows_by_id[fid]["share_id"],
                rel_path=rows_by_id[fid]["rel_path"],
                abs_path=rows_by_id[fid]["abs_path"],
                modality=rows_by_id[fid]["modality"],
                score=round(scores[fid], 6),
                snippet=(rows_by_id[fid]["extracted_text"] or "")[:200],
            )
            for fid in ranked_ids
        ]

        # Leg C: Merge optional federated Immich photo hits
        for rank, ih in enumerate(immich_hits, start=1):
            results.append(
                SearchHit(
                    file_id=-rank,
                    share_id="immich",
                    rel_path=str(ih.get("originalFileName", "photo")),
                    abs_path=str(ih.get("originalPath", "")),
                    modality="image",
                    score=round(1.0 / (k + rank), 6),
                    snippet="Immich smart photo match",
                )
            )
        results.sort(key=lambda h: h.score, reverse=True)
        return results[:limit]

    def find_duplicates(self) -> list[dict[str, Any]]:
        """Finds exact SHA-256 duplicate clusters for safe manual review (never auto-deletes)."""
        rows = self.conn.execute(
            """
            SELECT sha256, COUNT(*) AS cnt, SUM(size_bytes) AS total_bytes
            FROM ai_files
            WHERE status='indexed' AND sha256 IS NOT NULL AND sha256 != ''
            GROUP BY sha256
            HAVING cnt > 1
            """
        ).fetchall()
        clusters = []
        for r in rows:
            files = [
                dict(f)
                for f in self.conn.execute(
                    "SELECT id, rel_path, abs_path, size_bytes FROM ai_files WHERE sha256=?",
                    (r["sha256"],),
                ).fetchall()
            ]
            reclaimable = r["total_bytes"] - (files[0]["size_bytes"] if files else 0)
            clusters.append({"sha256": r["sha256"], "reclaimable_bytes": reclaimable, "files": files})
        return clusters

    def status_summary(self) -> dict[str, Any]:
        counts = dict(
            self.conn.execute("SELECT status, COUNT(*) FROM ai_files GROUP BY status").fetchall()
        )
        failures = [
            dict(r)
            for r in self.conn.execute(
                "SELECT id, rel_path, error_message FROM ai_files WHERE status='failed' LIMIT 50"
            ).fetchall()
        ]
        return {"counts": counts, "failures": failures}
