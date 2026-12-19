import csv
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

import playback_acceptance as qa


class AcceptanceTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.path = Path(folder.name) / "switch.csv"
        qa.template(self.path, "tv01", "build01", "clip01")
        with self.path.open(newline="") as f:
            self.rows = list(csv.DictReader(f))

    def fill(self):
        for row in self.rows:
            row.update(result="ok", resolve_ms="10", first_byte_ms="20",
                       frame_ms=str(int(row["trial"]) * 10 + 20), audio_ms="40",
                       old_close_ms="" if row["scenario"] == "cold" else "15",
                       black="0", wrong="0", double_audio="0", wasted_bytes="42")

    def test_blank_is_incomplete_and_template_never_overwrites(self):
        self.assertEqual(len(self.rows), 120)
        with self.assertRaises(FileExistsError):
            qa.template(self.path, "tv01", "build01", "clip01")
        report, ready = qa.summarize(self.rows)
        self.assertFalse(ready)
        self.assertIn("cold 0/30", report)
        self.assertNotIn("P95=0", report)

    def test_complete_nearest_rank_and_separate_scenarios(self):
        self.fill()
        self.rows[30]["frame_ms"] = "2000"
        self.rows[30]["first_byte_ms"] = "pre"
        report, ready = qa.summarize(self.rows[::-1])
        self.assertTrue(ready)
        self.assertIn("frame_ms n=30 P50=170 P95=310", report)
        self.assertIn("frame_ms n=30 P50=180 P95=320", report)
        self.assertIn("first_byte_ms n=29", report)
        self.assertIn("wasted_bytes=1260", report)

    def test_failures_and_missing_values_are_not_successful_samples(self):
        self.fill()
        self.rows[0].update(result="fail", frame_ms="", double_audio="1", black="1")
        self.rows[1].update(wrong="1")
        self.rows[2].update(wasted_bytes="")
        report, ready = qa.summarize(self.rows)
        self.assertFalse(ready)
        for field in ("fail=1", "double_audio=1", "black=1", "wrong=1",
                      "frame_ms n=28", "wasted_bytes=1218 (29/30)", "incomplete=1"):
            self.assertIn(field, report)

    def test_reject_duplicate_mixed_or_invalid_samples(self):
        self.fill()
        for change in ({"trial": "2"}, {"trial": "0"}, {"scenario": "other"},
                       {"device": "tv02"}, {"build": "new"}, {"fixture": "other"},
                       {"frame_ms": "-1"}, {"audio_ms": "NaN"}, {"black": "2"},
                       {"old_close_ms": "10"}, {"result": "unknown"}):
            with self.subTest(change=change), self.assertRaises(ValueError):
                qa.summarize([{**self.rows[0], **change}, *self.rows[1:]])

    def test_summary_cli_distinguishes_missing_trials_and_invalid_input(self):
        def run():
            return subprocess.run([sys.executable, qa.__file__, "summary", str(self.path)],
                                  capture_output=True, text=True)

        self.fill()
        for count, code in [(120, 0), (119, 1)]:
            with self.path.open("w", encoding="utf-8-sig", newline="") as f:
                writer = csv.DictWriter(f, fieldnames=qa.FIELDS)
                writer.writeheader()
                writer.writerows(self.rows[:count])
            result = run()
            self.assertEqual(result.returncode, code, result.stderr)
            self.assertIn(f"rapid {count - 90}/30", result.stdout)
        self.path.write_text("header,error\n", encoding="utf-8")
        self.assertEqual(run().returncode, 2)
