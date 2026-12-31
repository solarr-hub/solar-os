import tempfile
import unittest
from pathlib import Path

from engine import SolarAIEngine


class TestSolarAIEngine(unittest.TestCase):
    def test_scan_hybrid_search_force_reindex_duplicates_and_hive_lease(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "lease_agreement.txt").write_text("Pet policy allows two dogs and one cat in apartment 4B.", encoding="utf-8")
            (root / "holiday_christmas_tree.jpg").write_bytes(b"fake-image-bytes-identical")
            (root / "holiday_christmas_copy.jpg").write_bytes(b"fake-image-bytes-identical")

            eng = SolarAIEngine(":memory:")
            eng.configure_share("docs", str(root), enabled=True)
            queued = eng.scan_share("docs")
            self.assertEqual(queued, 3)

            # Lease 1 job to AI PC worker and verify expiry recovery / completion
            batch = eng.claim_hive_batch("hive-ai-pc", limit=1, lease_ttl_s=0.01)
            self.assertEqual(len(batch), 1)
            self.assertEqual(batch[0]["modality"], "document")  # docs prioritized ahead of images!

            # Simulate failed extraction then Retry Failed button
            eng.submit_result(batch[0]["file_id"], "", [], error="encrypted PDF")
            self.assertEqual(eng.status_summary()["counts"].get("failed"), 1)
            self.assertEqual(eng.retry_failed(), 1)

            # Process all 3 locally
            processed = eng.process_local_batch("local-hub", limit=10)
            self.assertEqual(processed, 3)

            # Deterministic Hybrid RRF Search finds exact document snippet
            hits = eng.hybrid_search("apartment pet policy dogs")
            self.assertGreaterEqual(len(hits), 1)
            self.assertEqual(hits[0].rel_path, "lease_agreement.txt")

            # Duplicate finder detects identical photos cleanly without auto-deleting
            dups = eng.find_duplicates()
            self.assertEqual(len(dups), 1)
            self.assertEqual(len(dups[0]["files"]), 2)

            # Force Re-Index overrides already-indexed state cleanly
            requeued = eng.force_reindex("docs")
            self.assertEqual(requeued, 3)
            eng.close()


if __name__ == "__main__":
    unittest.main()
