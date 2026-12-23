"""Run with python -m unittest discover -s tests -p test_inventory.py."""

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


SCRIPT = Path(__file__).resolve().parents[1] / "tools" / "inventory.py"


class InventoryTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name)
        self.source = self.base / "原片 01"
        self.source.mkdir()
        self.out = self.base / "清单" / "场次.json"

    def scan(self, *options, output=None, source=None, code=0):
        output = output or self.out
        result = subprocess.run(
            [sys.executable, "-X", "utf8", SCRIPT, source or self.source, "--out", output, *options],
            capture_output=True, encoding="utf-8",
        )
        self.assertEqual(result.returncode, code, result.stderr)
        if not code:
            return json.loads(output.read_text(encoding="utf-8"))

    def test_default_and_duplicate_scan(self):
        samples = {
            "甲/图.CR3": b"x" * (1024 * 1024 + 3), "甲/图.jpg": b"abcd",
            "甲/图.CR3.xmp": b"abc", "甲/图.XMP": b"123",
            "乙/图.jpg": b"abcd", "乙/二.jpg": b"ABCD",
            "乙/._图.jpg": b"abcd", "乙/笔记.txt": b"abcd",
        }
        for name, data in samples.items():
            path = self.source / name
            path.parent.mkdir(exist_ok=True)
            path.write_bytes(data)
        basic = self.scan()
        self.assertFalse(basic["duplicates_checked"])
        self.assertFalse(any("sha256" in row for row in basic["files"]))
        self.assertEqual(basic["summary"]["by_kind"], {"raw": 1, "jpeg": 3, "sidecar": 2})
        self.assertEqual(basic["companions"], [sorted(name for name in samples if name.startswith("甲/"))])
        full = self.scan("--duplicates", output=self.base / "重复.json")
        self.assertTrue(full["duplicates_checked"])
        self.assertEqual(full["duplicates"], [sorted(["甲/图.jpg", "乙/图.jpg"])])
        self.assertEqual(sum("sha256" in row for row in full["files"]), 5)
        self.assertEqual({p.relative_to(self.source).as_posix(): p.read_bytes()
                          for p in self.source.rglob("*") if p.is_file()}, samples)

    def test_exclusive_external_output(self):
        self.scan(output=self.source / "子目录" / "清单.json", code=2)
        self.assertEqual(list(self.source.iterdir()), [])
        self.assertEqual(self.scan()["files"], [])
        self.out.write_bytes(b"original")
        self.scan(code=2)
        self.assertEqual(self.out.read_bytes(), b"original")

    def test_hash_includes_final_partial_chunk(self):
        for name, suffix in (("a", b"X"), ("b", b"Y"), ("c", b"X")):
            (self.source / f"{name}.NEF").write_bytes(b"a" * (1024 * 1024) + suffix)
        self.assertEqual(self.scan("--duplicates")["duplicates"], [["a.NEF", "c.NEF"]])

    def test_symlinks(self):
        link = self.source / "loop"
        try:
            link.symlink_to(self.source, target_is_directory=True)
        except OSError as exc:
            self.skipTest(str(exc))
        (self.source / "link.jpg").symlink_to(self.base / "missing.jpg")
        self.assertEqual(self.scan()["summary"]["skipped_links"], 2)
        self.scan(source=link, output=self.base / "root.json", code=2)
        self.scan(output=link / "out.json", code=2)
        self.assertFalse((self.source / "out.json").exists())

    @unittest.skipUnless(sys.platform == "win32", "Windows junction")
    def test_junction(self):
        external = self.base / "external"
        external.mkdir()
        (external / "image.jpg").write_bytes(b"external")
        subprocess.run([
            "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
            "New-Item -ItemType Junction -Path link -Target (Resolve-Path ../external).Path | Out-Null",
        ], cwd=self.source, check=True)
        data = self.scan()
        self.assertEqual(data["summary"]["skipped_links"], 1)
        self.assertFalse(data["files"])
        self.scan(source=self.source / "link", output=self.base / "root.json", code=2)


if __name__ == "__main__":
    unittest.main()
