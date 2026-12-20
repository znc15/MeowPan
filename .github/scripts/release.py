"""Build GitHub release assets from the checked-out tag and CI binaries."""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import zipfile


def targets():
    systems = {
        "darwin": ["arm64", "amd64"],
        "windows": ["amd64", "arm64", "386"],
        "linux": ["amd64", "arm64", "arm", "386", "loong64", "riscv64", "ppc64le", "s390x"],
        "freebsd": ["amd64", "arm64"],
    }
    for system, arches in systems.items():
        for arch in arches:
            platform = "macos" if system == "darwin" else system
            cpu = "armv7" if arch == "arm" else arch
            ext = ".exe" if system == "windows" else ""
            yield {
                "target": f"{platform}-{cpu}", "os": system, "arch": arch,
                "binary": f"meowpan-{system}-{arch}{ext}",
            }


def release_notes(changelog, version, tag):
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?", version):
        raise ValueError(f"Invalid version: {version}")
    if tag != f"v{version}":
        raise ValueError(f"Tag {tag} does not match package.json v{version}")
    sections = re.split(r"^## +", changelog, flags=re.MULTILINE)[1:]
    heading = re.compile(rf"{re.escape(tag)} - \d{{4}}-\d{{2}}-\d{{2}}")
    entries = [s.partition("\n")[2].strip() for s in sections if heading.fullmatch(s.split("\n")[0])]
    if len(entries) != 1 or not entries[0]:
        raise ValueError(f"Expected one nonempty changelog section: ## {tag} - YYYY-MM-DD")

    return f"""### 下载与启动

- **自建网盘**：选择 `meowpan-{tag}-系统-架构`，已内置网页和 OpenAPI。Apple 芯片选 `macos-arm64`，Intel Mac 选 `macos-amd64`；常见 64 位 Windows 或 Linux 电脑选对应的 `amd64`。
- **Windows 文件同步**：下载 `meowpan-sync-{tag}-windows-amd64.zip`，解压后运行 `MeowPan.Sync.exe`，连接已有站点。
- **独立网页**：`meowpan-{tag}-web.tar.gz` 适用于前后端分离、同域反向代理部署。

新建站点时，先将 `MEOWPAN_BASE_URL` 设为站点地址，在解压目录运行 `./meowpan --web-mode=embedded`（Windows 用 `.\\meowpan.exe --web-mode=embedded`），打开 [本机网盘](http://127.0.0.1:8080/) 注册管理员。已有站点请先阅读下方升级说明。

{entries[0]}
"""


def check_binary(path, target):
    info = subprocess.check_output(["go", "version", "-m", path], text=True)
    settings = dict(re.findall(r"^\s*build\s+([^=\s]+)=(.*)$", info, re.MULTILINE))
    expected = {"GOOS": target["os"], "GOARCH": target["arch"], "-tags": "embedweb"}
    if target["arch"] == "arm":
        expected["GOARM"] = "7"
    for key, value in expected.items():
        if settings.get(key) != value:
            raise ValueError(f"{path}: expected {key}={value}, got {settings.get(key)}")


def archive(destination, files):
    if destination.suffix == ".zip":
        with zipfile.ZipFile(destination, "w", zipfile.ZIP_DEFLATED) as bundle:
            for name, path in files.items():
                bundle.write(path, name)
    else:
        with tarfile.open(destination, "w:gz", compresslevel=6) as bundle:
            for name, path in files.items():
                entry = bundle.gettarinfo(path, arcname=name)
                # Artifact downloads strip the executable bit.
                entry.mode = 0o755 if name == "meowpan" else 0o644
                with path.open("rb") as stream:
                    bundle.addfile(entry, stream)


def package(tag, notes):
    inputs, output = Path("dist/inputs"), Path("dist/publish/packages")
    output.mkdir(parents=True)
    docs = {
        "README.md": Path("README.md"),
        "assets/readme/workspace-light.webp": Path("assets/readme/workspace-light.webp"),
        "assets/readme/workspace-dark.webp": Path("assets/readme/workspace-dark.webp"),
        "CHANGELOG.md": Path("CHANGELOG.md"),
        "LICENSE-LobeHub.txt": Path("app/src/pages/admin/brands/LICENSE-LobeHub.txt"),
    }
    for target in targets():
        binary = inputs / target["binary"]
        check_binary(binary, target)
        windows = target["os"] == "windows"
        suffix = "zip" if windows else "tar.gz"
        name = "meowpan.exe" if windows else "meowpan"
        asset = output / f"meowpan-{tag}-{target['target']}.{suffix}"
        archive(asset, {name: binary, **docs})
        print(asset)

    sync = inputs / "MeowPan.Sync.exe"
    if not sync.stat().st_size:
        raise ValueError("Empty sync client")
    archive(output / f"meowpan-sync-{tag}-windows-amd64.zip", {
        sync.name: sync, "README.md": Path("desktop/README.md"),
    })
    web = inputs / "web.tar.gz"
    with tarfile.open(web) as bundle:
        if not bundle.getmember("./index.html").size:
            raise ValueError("Empty web bundle")
    shutil.copyfile(web, output / f"meowpan-{tag}-web.tar.gz")
    (output.parent / "notes.md").write_text(notes, encoding="utf-8")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["prepare", "package"])
    args = parser.parse_args()
    version = json.loads(Path("package.json").read_text("utf-8"))["version"]
    app = json.loads(Path("app/package.json").read_text("utf-8"))
    lock = json.loads(Path("app/package-lock.json").read_text("utf-8"))
    if not version == app["version"] == lock["version"] == lock["packages"][""]["version"]:
        raise ValueError("Align package.json, app/package.json and app/package-lock.json versions")
    tag = os.environ["GITHUB_REF_NAME"] if os.getenv("GITHUB_REF_TYPE") == "tag" else f"v{version}"
    notes = release_notes(Path("CHANGELOG.md").read_text("utf-8"), version, tag)
    if args.action == "package":
        package(tag, notes)
    elif os.getenv("GITHUB_OUTPUT"):
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            print(f"version={version}", file=output)
            print(f"targets={json.dumps(list(targets()))}", file=output)
    else:
        print(notes)


if __name__ == "__main__":
    main()
