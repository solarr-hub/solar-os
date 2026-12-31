"""SolarOS HIVE Offload Worker — Runs on your Windows Gaming PC / AI PC / Mac over LAN.
Automatically pauses GPU indexing the second you launch a game so you never lose FPS.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import subprocess
import sys
import time
import urllib.request
from pathlib import Path

KNOWN_GAME_PROCESSES = {
    "valorant-win64-shipping.exe",
    "cs2.exe",
    "cyberpunk2077.exe",
    "eldenring.exe",
    "palworld-win64-shipping.exe",
    "fortniteclient-win64-shipping.exe",
    "cod.exe",
    "javaw.exe",
}


def is_gaming_active() -> bool:
    """Detects active games on Windows so HIVE pauses GPU indexing cleanly."""
    if sys.platform != "win32":
        return False
    try:
        out = subprocess.check_output(["tasklist", "/FO", "CSV", "/NH"], text=True, timeout=3)
        lower = out.lower()
        return any(proc in lower for proc in KNOWN_GAME_PROCESSES)
    except Exception:
        return False


def post_json(url: str, payload: dict) -> dict:
    req = urllib.request.Request(
        url,
        data=json.dumps(payload).encode("utf-8"),
        headers={"Content-Type": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=15) as resp:
        return json.loads(resp.read().decode("utf-8"))


def main() -> None:
    parser = argparse.ArgumentParser(description="SolarOS HIVE LAN GPU Offload Worker")
    parser.add_argument("--indexer", default="http://127.0.0.1:7075", help="Hub AI Indexer URL")
    parser.add_argument("--worker-id", default="hive-ai-pc")
    parser.add_argument("--batch-size", type=int, default=16)
    parser.add_argument("--poll-seconds", type=float, default=5.0)
    args = parser.parse_args()

    base = args.indexer.rstrip("/")
    print(f"[Solar HIVE] Worker '{args.worker_id}' connected to {base} (auto-pause on gaming enabled)")
    while True:
        if is_gaming_active():
            print("[Solar HIVE] Game detected — pausing GPU indexing to protect FPS...")
            time.sleep(args.poll_seconds * 2)
            continue
        try:
            claimed = post_json(f"{base}/api/v1/ai/hive/claim", {"worker_id": args.worker_id, "limit": args.batch_size})
            jobs = claimed.get("jobs", [])
            if not jobs:
                time.sleep(args.poll_seconds)
                continue
            for job in jobs:
                p = Path(job["abs_path"])
                try:
                    raw = p.read_bytes()
                    digest = hashlib.sha256(raw).hexdigest()
                    text = raw.decode("utf-8", errors="ignore")[:50_000] if job["modality"] == "document" else p.stem
                    post_json(
                        f"{base}/api/v1/ai/hive/submit",
                        {"file_id": job["file_id"], "extracted_text": text, "embedding": [], "sha256": digest},
                    )
                except Exception as exc:
                    post_json(f"{base}/api/v1/ai/hive/submit", {"file_id": job["file_id"], "error": str(exc)})
        except KeyboardInterrupt:
            print("\n[Solar HIVE] Worker stopped cleanly.")
            return
        except Exception as exc:
            print(f"[Solar HIVE] Hub unreachable ({exc}); retrying in {args.poll_seconds}s...")
            time.sleep(args.poll_seconds)


if __name__ == "__main__":
    main()
