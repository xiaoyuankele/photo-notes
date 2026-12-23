"""Read-only photo inventory. Python 3.10+, no external dependencies."""

import argparse
import hashlib
import json
import os
import stat
from collections import Counter, defaultdict
from pathlib import Path


FORMATS = {
    "raw": "3fr arw cr2 cr3 crw dcr dng erf fff gpr iiq kdc mef mos mrw nef nrw orf pef raf raw rw2 rwl sr2 srf srw x3f",
    "jpeg": "jpe jpeg jpg jfif",
    "image": "avif bmp heic heif hif jxl png tif tiff webp",
    "sidecar": "aae acr cos dop pp3 xmp",
    "project": "afphoto psb psd xcf",
}
KIND = {f".{ext}": kind for kind, exts in FORMATS.items() for ext in exts.split()}


def is_link(info):
    # Windows junctions are reparse points even on Python versions without isjunction().
    return stat.S_ISLNK(info.st_mode) or bool(
        getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT
    )


def digest(path, original):
    def check(current):
        if (is_link(current) or not os.path.samestat(original, current)
                or current.st_size != original.st_size
                or current.st_mtime_ns != original.st_mtime_ns):
            raise OSError("文件在扫描期间发生变化")

    check(path.lstat())
    sha = hashlib.sha256()
    with path.open("rb") as stream:
        check(os.fstat(stream.fileno()))
        while chunk := stream.read(1024 * 1024):
            sha.update(chunk)
        check(os.fstat(stream.fileno()))
    return sha.hexdigest()


def inventory(root, duplicates=False):
    files, errors = [], []
    sizes, hashes, stems = defaultdict(list), defaultdict(list), defaultdict(list)
    pending = [root]
    skipped = 0

    def report(path, exc):
        errors.append({"path": path.relative_to(root).as_posix(), "error": exc.strerror or str(exc)})

    while pending:
        folder = pending.pop()
        try:
            entries = sorted(folder.iterdir(), key=lambda p: p.name)
        except OSError as exc:
            report(folder, exc)
            continue
        for path in entries:
            try:
                info = path.lstat()
            except OSError as exc:
                report(path, exc)
                continue
            if is_link(info):
                skipped += 1
                continue
            if stat.S_ISDIR(info.st_mode):
                pending.append(path)
                continue
            kind = KIND.get(path.suffix.lower())
            if not kind or not stat.S_ISREG(info.st_mode) or path.name.startswith("._"):
                continue
            relative = path.relative_to(root).as_posix()
            row = {"path": relative, "kind": kind, "bytes": info.st_size}
            files.append(row)
            if duplicates:
                sizes[info.st_size].append((row, info))
            # Both IMG.xmp and IMG.CR3.xmp may describe IMG.CR3.
            stem = Path(path.stem)
            if kind == "sidecar" and stem.suffix.lower() in KIND:
                stem = stem.with_suffix("")
            stems[folder, stem.name.casefold()].append(relative)

    for group in sizes.values():
        if len(group) < 2:
            continue
        for row, original in group:
            path = root / row["path"]
            try:
                row["sha256"] = digest(path, original)
                hashes[row["sha256"]].append(row["path"])
            except OSError as exc:
                report(path, exc)

    copies = sorted(sorted(group) for group in hashes.values() if len(group) > 1)
    companions = sorted(group for group in stems.values() if len(group) > 1)
    return {
        "summary": {
            "files": len(files), "bytes": sum(row["bytes"] for row in files),
            "by_kind": Counter(row["kind"] for row in files), "skipped_links": skipped,
            "duplicate_groups": len(copies), "companion_groups": len(companions),
            "errors": len(errors),
        },
        "duplicates_checked": duplicates,
        "files": sorted(files, key=lambda row: row["path"]),
        "duplicates": copies, "companions": companions, "errors": errors,
    }


def main():
    parser = argparse.ArgumentParser(description="只读盘点摄影文件，输出相对路径清单。")
    parser.add_argument("source_dir", type=Path, help="原片目录")
    parser.add_argument("--out", type=Path, required=True, help="原片目录以外的新 JSON 文件")
    parser.add_argument("--duplicates", action="store_true", help="对大小相同的文件分块计算 SHA-256")
    args = parser.parse_args()
    try:
        source = args.source_dir.expanduser()
        if is_link(source.lstat()) or not source.is_dir():
            parser.error("原片路径必须是实际目录，不能是链接或联接。")
        root = source.resolve(strict=True)
        output = args.out.expanduser()
        # Resolve only the parent. An existing output symlink must fail exclusive creation.
        output = output.parent.resolve() / output.name
        if output.suffix.lower() != ".json":
            parser.error("输出文件应使用 .json 后缀。")
        if output.is_relative_to(root) or any(
            ancestor.exists() and ancestor.samefile(root) for ancestor in output.parents
        ):
            parser.error("清单必须保存在原片目录之外。")
        if os.path.lexists(output):
            parser.error("输出文件已存在，请换用新文件名。")
        data = inventory(root, args.duplicates)
        output.parent.mkdir(parents=True, exist_ok=True)
        with output.open("x", encoding="utf-8", errors="backslashreplace") as stream:
            json.dump(data, stream, indent=2, ensure_ascii=False)
            stream.write("\n")
    except (OSError, RuntimeError) as exc:
        parser.error(str(exc))
    print(json.dumps(data["summary"]))
    return 1 if data["errors"] else 0


if __name__ == "__main__":
    raise SystemExit(main())
