"""Exercise the real CLI in a disposable copy, never the project library."""

import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


class LibraryTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        tools = root / "tools"
        tools.mkdir()
        self.script = tools / "library.py"
        shutil.copyfile(Path(__file__).resolve().parents[1] / "tools" / "library.py", self.script)
        self.source = root / "library.json"
        self.template = tools / "workbench.html"
        self.output = root / "摄影手记.html"
        self.output.write_text("旧页面", encoding="utf-8")
        self.template.write_text("<script>__LIBRARY_JSON__</script>", encoding="utf-8")
        self.work = dict(id="w-01", type="作品", title="清晨", author="Liu",
                         tags=["窗边"], related=["a_1"], note="RAW", url="https://example.org/1")
        self.author = dict(id="a_1", type="作者", title="Liu", author="Liu", tags=[], related=[])
        self.write([self.work, self.author])

    def write(self, records):
        self.source.write_text(json.dumps(records, ensure_ascii=False), encoding="utf-8")

    def cli(self, *args, code=0):
        result = subprocess.run(
            [sys.executable, self.script, *args], cwd=self.script.parent,
            capture_output=True, encoding="utf-8",
        )
        self.assertEqual(result.returncode, code, result.stderr)
        return result.stdout

    def test_search(self):
        result = self.cli("窗边", "raw", "LIU")
        self.assertIn("w-01\t作品\t清晨\tLiu\thttps://example.org/1", result)
        self.assertIn("命中 1 条", result)
        self.assertIn("raw→资料记录", result)
        self.assertIn("未标收藏", result)
        self.assertIn("命中 1 条", self.cli("窗边 raw"))
        self.assertIn("命中 0 条", self.cli("清晨", "室外"))
        self.assertIn("命中 2 条", self.cli("a_1"))

    def test_invalid_records_cannot_replace_output(self):
        bad = (dict(id="a_1"), dict(id="w/1"), dict(author=" "), dict(type="图片"),
               dict(tags=1), dict(related=[3]), dict(related=["missing"]), dict(related=["w-01"]),
               dict(url="https:///broken"), dict(evidenceUrl="javascript:x"),
               dict(url="https://a b"), dict(url="http://host:99999"), dict(note=False))
        for fields in bad:
            with self.subTest(fields=fields):
                self.write([dict(self.work, **fields), self.author])
                self.cli("--build", code=2)
        self.write([self.work, dict(self.author, url=self.work["url"])])
        self.cli("--build", code=2)
        self.assertEqual(self.output.read_text(encoding="utf-8"), "旧页面")

    def test_user_export_is_read_only(self):
        other = self.source.with_name("导出 副本.json")
        other.write_text(json.dumps([self.author]), encoding="utf-8-sig")
        self.assertIn("命中 1 条", self.cli("--file", other, "Liu"))
        self.cli("--file", other, "--build", code=2)
        self.assertEqual(self.output.read_text(encoding="utf-8"), "旧页面")

    def test_build_round_trip(self):
        records = [dict(self.work, note="</script><script>\u2028测试\n__LIBRARY_JSON__"), self.author]
        self.write(records)
        before = self.source.read_bytes()
        self.cli("--build")
        html = self.output.read_text(encoding="utf-8")
        self.assertEqual(html.count("</script>"), 1)
        self.assertEqual(json.loads(html.removeprefix("<script>").removesuffix("</script>")), records)
        self.assertEqual(self.source.read_bytes(), before)

    def test_invalid_template(self):
        for count in [0, 2]:
            self.template.write_text("__LIBRARY_JSON__" * count, encoding="utf-8")
            self.cli("--build", code=2)
            self.assertEqual(self.output.read_text(encoding="utf-8"), "旧页面")


if __name__ == "__main__":
    unittest.main()
