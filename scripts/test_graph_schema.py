"""Check the graph validator against byte boundaries for multibyte IDs."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


VALIDATOR = Path(__file__).with_name("check-graph-schema.py")


class ComponentIDTests(unittest.TestCase):
    def test_utf8_byte_limit(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory) / "synthetic.json"
            for character, limit in (("a", 256), ("é", 128), ("😀", 64)):
                for count in (limit, limit + 1):
                    with self.subTest(byte_length=len((character * count).encode("utf-8"))):
                        graph = {
                            "schema_version": "1.0",
                            "collected_at": "2026-01-01T00:00:00Z",
                            "origin": "synthetic",
                            "nodes": [{"id": character * count, "kind": "service", "name": "Fixture"}],
                            "edges": [],
                        }
                        fixture.write_text(json.dumps(graph), encoding="utf-8")
                        result = subprocess.run(
                            [sys.executable, VALIDATOR, fixture], capture_output=True, text=True
                        )
                        self.assertEqual(result.returncode, int(count > limit), result.stderr)
                        if count > limit:
                            self.assertIn("failed x-maxUtf8Bytes validation", result.stderr)


if __name__ == "__main__":
    unittest.main()
