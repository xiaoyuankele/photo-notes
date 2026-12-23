"""Collect the Windows build's local dependency notices. Python 3.10+."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]


def project_environment():
    """Keep subprocess scratch space in this checkout, without changing system settings."""
    tmp = ROOT / "build" / ".tmp"
    cache = ROOT / "build" / ".cache"
    for directory in (tmp, cache / "go", cache / "npm"):
        directory.mkdir(parents=True, exist_ok=True)
    for name in ("TEMP", "TMP", "TMPDIR", "GOTMPDIR"):
        os.environ[name] = str(tmp)
    os.environ["GOCACHE"] = str(cache / "go")
    os.environ["npm_config_cache"] = str(cache / "npm")
    tempfile.tempdir = str(tmp)


FRONTEND = ROOT / "frontend"
OUTPUT = ROOT / "release" / "THIRD-PARTY-NOTICES.txt"
WAILS = "github.com/wailsapp/wails/v3"
RUNTIME = "@wailsio/runtime"
NOTICE = re.compile(r"(?:^|[-_.])(licen[cs]e|copying|notice|patents|authors)(?:$|[-_.])", re.I)
TEMPLATE = (
    "{{if and .Module (not .Module.Main)}}"
    "{{with .Module}}{{if .Replace}}{{with .Replace}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}"
    "{{else}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}|{{.Dir}}{{end}}"
)


def read(path):
    return path.read_text(encoding="utf-8-sig").rstrip("\n")


def notices(root, folders):
    """Include package-specific terms on the path from each imported package to its module."""
    found = {}
    for folder in folders:
        for path in folder.iterdir():
            if path.is_file() and NOTICE.search(path.name) and path.suffix.lower() in ("", ".md", ".txt", ".rst"):
                found[path.relative_to(root).as_posix()] = read(path)
    return found


def section(header, entries):
    if not entries or not all(text.strip() for text in entries.values()):
        raise ValueError(f"找不到完整的许可或声明文件，请核对 {header}")
    parts = ["=" * 72, header]
    for name, text in sorted(entries.items()):
        parts.extend(["", f"--- {name} ---", "", text])
    return "\n".join(parts)


def go_notices(arch, tags, target="windows"):
    env = dict(os.environ, GOOS=target, GOARCH=arch, CGO_ENABLED="0", GOPROXY="off")

    def go(*args):
        return subprocess.check_output(["go", *args], cwd=ROOT, env=env, encoding="utf-8")

    info = json.loads(go("env", "-json", "GOROOT", "GOVERSION"))
    goroot = Path(info["GOROOT"])
    parts = [section("Go runtime and standard library " + info["GOVERSION"], notices(goroot, [goroot]))]
    modules = {}
    lines = go("list", "-mod=readonly", "-deps", f"-tags={tags}", "-f", TEMPLATE, ".")
    for line in lines.splitlines():
        if not line:
            continue
        name, version, module, package = line.split("|")
        if not version or not module:
            raise ValueError("本地替换模块缺少版本或目录，请单独确认其来源及许可")
        root, folder = Path(module), Path(package)
        folder.relative_to(root)
        folders = modules.setdefault((name, version, root), set())
        while folder != root:
            folders.add(folder)
            folder = folder.parent
        folders.add(root)
    wails = None
    for (name, version, root), folders in sorted(modules.items()):
        entries = notices(root, folders)
        if name == WAILS:
            wails = version, root
        parts.append(section(f"Go module {name} {version}", entries))
    return parts, wails


def runtime_notices(root, meta, wails, entries):
    """The published Wails runtime may omit LICENSE and embed notices in JavaScript."""
    if not entries:
        if not wails or wails[0] != "v" + meta["version"] or meta["license"] != "MIT":
            raise ValueError("Wails 运行时缺少许可证，无法与同版本 Go 模块核对")
        module = wails[1]
        local = json.loads(read(module / "internal/runtime/desktop" / RUNTIME / "package.json"))
        if any(local[k] != meta[k] for k in ("name", "version", "license", "repository")):
            raise ValueError("Wails 运行时的来源或版本不匹配")
        entries[f"{WAILS} {wails[0]} / LICENSE (same repository)"] = read(module / "LICENSE")
    for path in sorted((root / "dist").rglob("*.js")):
        text = read(path)
        for block in re.findall(r"/\*.*?\*/|(?:^//[^\n]*\n?)+", text, re.S | re.M):
            if "copyright" in block.lower():
                # nanoid.js continues the line comment with unrelated code notes.
                entries[path.relative_to(root).as_posix()] = block.split("// This alphabet uses")[0].rstrip()
            elif path.name == "index.js" and "(c) Lea Anthony" in block:
                entries["dist/index.js"] = block


def npm_notices(wails):
    lock = json.loads(read(FRONTEND / "package-lock.json"))["packages"]
    parts = []
    for key, package in sorted(lock.items()):
        if not key or package.get("dev"):
            continue
        root = (FRONTEND / key).resolve()
        root.relative_to((FRONTEND / "node_modules").resolve())
        if package.get("optional") and not root.exists():
            continue
        meta = json.loads(read(root / "package.json"))
        name, version = meta["name"], meta["version"]
        if key.split("node_modules/")[-1] != name or version != package["version"]:
            raise ValueError(f"{key} 的本地安装与 package-lock.json 不一致")
        entries = notices(root, [root])
        if name == RUNTIME:
            runtime_notices(root, meta, wails, entries)
        parts.append(section(f"npm {name} {version} ({meta.get('license', 'see below')})", entries))
    return parts


def main():
    project_environment()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arch", default="amd64", choices=["amd64", "arm64"])
    parser.add_argument("--tags", default="", help="与发布时 go build -tags 一致")
    parser.add_argument("--check", action="store_true", help="只验证已生成的文件")
    args = parser.parse_args()
    go_parts, wails = go_notices(args.arch, args.tags)
    npm_parts = npm_notices(wails)
    header = (
        "THIRD-PARTY NOTICES\n"
        f"Target: windows/{args.arch}, CGO_ENABLED=0, Go tags: {args.tags or '(default)'}\n"
        f"{len(go_parts)-1} Go modules and {len(npm_parts)} npm packages, plus Go runtime.\n"
        "Generated from local dependency files by tools/notices.py."
    )
    output = ("\n\n".join([header, *go_parts, *npm_parts]) + "\n").encode("utf-8")
    if args.check:
        if not OUTPUT.exists() or OUTPUT.read_bytes() != output:
            raise ValueError("声明文件缺失或与当前依赖不一致，请用相同参数去掉 --check 后重新生成")
    else:
        OUTPUT.parent.mkdir(parents=True, exist_ok=True)
        with tempfile.NamedTemporaryFile(dir=OUTPUT.parent, delete=False) as out:
            tmp = Path(out.name)
        try:
            tmp.write_bytes(output)
            tmp.replace(OUTPUT)
        finally:
            tmp.unlink(missing_ok=True)
    print(f"{OUTPUT.name}  Go: {len(go_parts)-1}  npm: {len(npm_parts)}  bytes: {len(output)}")


if __name__ == "__main__":
    try:
        main()
    except (OSError, KeyError, ValueError, subprocess.CalledProcessError) as exc:
        sys.exit(f"notices: {exc}")
