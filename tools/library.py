"""Validate, search and embed the local reference library. Python 3.10+."""

import argparse
import json
import re
import sys
import tempfile
from pathlib import Path
from urllib.parse import urlsplit


ROOT = Path(__file__).resolve().parents[1]
TYPES = ("作者", "作品", "文献", "开源工具")
LABELS = {"id": "编号", "title": "题名", "author": "作者", "date": "日期", "type": "类型",
          "status": "状态", "tags": "标签", "practice": "练习", "note": "资料记录", "why": "个人笔记",
          "license": "许可", "platforms": "平台", "related": "关联编号", "checked": "核对日",
          "url": "链接", "evidenceUrl": "补充来源", "favorite": "收藏"}
MARKER = "__LIBRARY_JSON__"


def check_url(value, label):
    try:
        parsed = urlsplit(value)
        if (parsed.scheme in {"http", "https"} and parsed.hostname
                and not re.search(r"[\x00-\x20\x7f\\\s]", value)):
            # Reading .port also rejects malformed or out-of-range port numbers.
            _ = parsed.port
            return
    except ValueError:
        pass
    raise ValueError(f"{label} 必须是带主机名的 HTTP(S) 地址或空字符串")


def validate(records):
    if not isinstance(records, list):
        raise ValueError("资料库顶层必须是 JSON 数组")
    ids, urls = set(), {}
    for index, row in enumerate(records, start=1):
        if not isinstance(row, dict):
            raise ValueError(f"第 {index} 条必须是对象")
        for key in ("id", "type", "title", "author"):
            if not isinstance(row.get(key), str) or not row[key].strip():
                raise ValueError(f"第 {index} 条的 {key} 必须是非空字符串")
        uid = row["id"]
        if not re.fullmatch(r"[A-Za-z0-9_-]+", uid):
            raise ValueError(f"第 {index} 条 id 只能包含英文字母、数字、连字符与下划线")
        if uid in ids:
            raise ValueError(f"重复 id {uid}")
        ids.add(uid)
        if row["type"] not in TYPES:
            raise ValueError(f"{uid} 的 type 必须是{'、'.join(TYPES)}之一")
        for key in ("tags", "related"):
            if not isinstance(row.get(key), list) or not all(isinstance(v, str) for v in row[key]):
                raise ValueError(f"{uid} 的 {key} 必须是字符串数组")
        for key, value in row.items():
            if key not in ("tags", "related") and not isinstance(value, str):
                raise ValueError(f"{uid} 的 {key} 必须是字符串")
            if key in ("url", "evidenceUrl") and value:
                check_url(value, f"{uid} 的 {key}")
        url = row.get("url")
        if url:
            if url in urls:
                raise ValueError(f"{uid} 与 {urls[url]} 的 url 重复，请核对来源")
            urls[url] = uid
    for row in records:
        for target in row["related"]:
            if target == row["id"] or target not in ids:
                raise ValueError(f"{row['id']} 的 related 需要指向其他已有记录，发现 {target!r}")


def search(records, keywords):
    terms = [word.casefold() for keyword in keywords for word in keyword.split()]
    for row in records:
        fields = {k: (" ".join(v) if isinstance(v, list) else v).casefold() for k, v in row.items()}
        matches = [[LABELS.get(k, k) for k, v in fields.items() if term in v] for term in terms]
        if all(matches):
            yield row, " / ".join(f"{term}→{'、'.join(names)}" for term, names in zip(terms, matches))


def build(records):
    template = (ROOT / "tools" / "workbench.html").read_text(encoding="utf-8")
    if template.count(MARKER) != 1:
        raise ValueError(f"页面模板必须包含且仅包含一个 {MARKER}")
    payload = json.dumps(records, ensure_ascii=False, separators=(",", ":"))
    payload = payload.replace("<", r"\u003c").replace("\u2028", r"\u2028").replace("\u2029", r"\u2029")
    target = ROOT / "摄影手记.html"
    # A sibling temporary file keeps the final replace on the same filesystem.
    stream = tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=ROOT, delete=False)
    temp = Path(stream.name)
    try:
        with stream:
            stream.write(template.replace(MARKER, payload))
        temp.replace(target)
    finally:
        temp.unlink(missing_ok=True)
    return target


def main():
    parser = argparse.ArgumentParser(description="校验并检索摄影资料库。多个关键词须同时命中。")
    parser.add_argument("keywords", nargs="*", help="检索词，省略时列出全部记录")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--file", type=Path, help="只读校验并搜索其他 JSON 资料库")
    mode.add_argument("--build", action="store_true", help="从项目资料库更新摄影手记.html")
    args = parser.parse_args()
    try:
        source = args.file or ROOT / "library.json"
        if not args.file and not source.exists():
            source = ROOT / "examples" / "library.json"
        records = json.loads(source.read_text(encoding="utf-8-sig"))
        validate(records)
        if args.build:
            print(f"已生成 {build(records).name}，共 {len(records)} 条。")
            if not args.keywords:
                return
        hits = list(search(records, args.keywords))
        for row, matches in hits:
            print(*(row.get(key, "") for key in ("id", "type", "title", "author", "url", "status")),
                  "已收藏" if row.get("favorite") == "1" else "未标收藏", matches, sep="\t")
        print(f"命中 {len(hits)} 条，共 {len(records)} 条。")
    except (OSError, ValueError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    # Windows pipes may default to a legacy encoding that loses names and titles.
    sys.stdout.reconfigure(encoding="utf-8")
    sys.stderr.reconfigure(encoding="utf-8", errors="backslashreplace")
    main()
