"""Build the ARMv7 KPM package, matching installer and versioned release ZIPs."""

import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parents[1]
DIST = ROOT / "dist"
PROGRAM = "./cmd/discodle"
ENV = dict(os.environ, GOOS="linux", GOARCH="arm", GOARM="7", CGO_ENABLED="0")
HOOKS = ("manifest.json", "install.sh", "launch.sh", "uninstall.sh",
         "launcher-files.sh", "scriptlets/Discodle.sh", "menu.json")
ASSETS = (
    "Inter-Strong.ttf", "Inter-Text.ttf", "Inter-OFL.txt",
    "TC-Medium.ttf", "OFL.txt", "Emoji.ttf", "emoji-OFL.txt",
    "mandarin.bin", "mandarin-LICENSE.txt", "Discodle.jpg",
)
INSTALLER = "Install-Discodle.sh"
DOCS = ("README.md", "docs/architecture.md", "docs/platform.md", "docs/discord.md", "docs/authentication.md",
        "docs/ime.md", "docs/renderer.md", "docs/launcher.md", "docs/qr-login.md", "docs/voice.md",
        "docs/chat-tools-zh-TW.md", "docs/idle.md")
GO_DIRS = ("cmd/discodle", "cmd/voiceprobe", "internal/audio", "internal/call", "internal/client", "internal/display",
           "internal/kindle", "internal/kindle/audio", "internal/ui", "internal/vault", "internal/ime", "internal/voice",
           "internal/zone")


def go(*args):
    return subprocess.check_output(["go", *args], cwd=ROOT, env=ENV, encoding="utf-8").strip()


def notices():
    """Include the Go runtime and each linked external module's own notices."""
    fmt = "{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}|{{.Dir}}{{end}}{{end}}"
    modules = {"Go": Path(go("env", "GOROOT"))}
    for line in go("list", "-deps", "-f", fmt, PROGRAM).splitlines():
        if line:
            name, path = line.split("|", 1)
            modules[name] = Path(path)
    chunks = []
    for name, folder in sorted(modules.items()):
        found = False
        for filename in ("LICENSE", "LICENSE.txt", "LICENSE.md", "MIT", "COPYING", "NOTICE", "PATENTS"):
            source = folder / filename
            if source.is_file() and not source.is_symlink():
                chunks.append(f"--- {name} / {filename} ---\n\n".encode() + source.read_bytes())
                found |= filename not in ("NOTICE", "PATENTS")
        if not found:
            raise RuntimeError(f"Missing license for {name}")
    return b"\n\n".join(chunks)


def source(folder, name):
    path = ROOT / folder / name
    if path.is_symlink() or not path.is_file() or path.parent.resolve() != path.parent:
        raise RuntimeError(f"Expected a regular file: {folder}/{name}")
    data = path.read_bytes()
    return data if name.endswith((".ttf",".bin",".jpg")) else data.replace(b"\r\n", b"\n")


def put(archive, name, data):
    item = tarfile.TarInfo(name)
    item.size = len(data)
    item.mode = 0o755 if name == "discodle" or name.endswith(".sh") else 0o644
    item.mtime = 946684800  # Stable timestamp within FAT's supported range.
    archive.addfile(item, io.BytesIO(data))


def zip_entry(archive, name, data):
    entry = zipfile.ZipInfo(name, (2000, 1, 1, 0, 0, 0))
    entry.create_system = 3  # Unix file permissions, even when built on Windows.
    entry.external_attr = (0o100755 if name.endswith(".sh") else 0o100644) << 16
    archive.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED)


def source_files():
    yield from DOCS
    yield from (".gitattributes", ".gitignore", "go.mod", "go.sum")
    yield from ("assets/" + name for name in ASSETS)
    yield from ("tools/package.py", "tools/build_ime.py", "tools/test_kpm.py")
    yield from ("package/" + name for name in (*HOOKS, INSTALLER))
    # Only direct Go sources and tests, never local state or generated outputs.
    for folder in GO_DIRS:
        for path in sorted((ROOT / folder).glob("[a-zA-Z]*.go")):
            yield folder + "/" + path.name


def exports(work, package, installer):
    parts = json.loads(source("package", "manifest.json"))["version"]
    if len(parts) != 3 or any(type(part) is not int or part < 0 for part in parts):
        raise ValueError("Expected a three-part numeric KPM version")
    version = ".".join(map(str, parts))
    release = work / f"Discodle-PW4-{version}.zip"
    sources = work / f"Discodle-source-{version}.zip"
    with zipfile.ZipFile(release, "w") as archive:
        zip_entry(archive, package.name, package.read_bytes())
        zip_entry(archive, "documents/" + installer.name, installer.read_bytes())
        for name in DOCS:
            zip_entry(archive, name, source("", name))
    with zipfile.ZipFile(sources, "w") as archive:
        for name in source_files():
            zip_entry(archive, name, source("", name))
    return release, sources


def repository(work, package):
    """Produce a relocatable, single-package KPM v2 repository."""
    info = json.loads(source("package", "manifest.json"))
    version = ".".join(map(str, info["version"]))
    target = "-".join(info["supported_platforms"])
    relative = f"packages/discodle/artifacts/discodle_{version}_{target}.kpkg"
    artifact = work / relative
    artifact.parent.mkdir(parents=True, exist_ok=True)
    artifact.write_bytes(package.read_bytes())
    record = {k: info[k] for k in ("name", "author", "description")}
    record["artifacts"] = [dict(url=relative, **{
        k: info[k] for k in ("version", "dependencies", "supported_platforms")
    })]
    manifest = work / "manifest.json"
    manifest.write_text(json.dumps({
        "manifest_version": 2, "id": "avianjay", "name": "AvianJay",
        "description": "AvianJay Kindle packages", "packages": {"discodle": record}
    }, indent=2) + "\n", encoding="utf-8")
    return artifact, manifest


def main():
    DIST.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=DIST) as directory:
        work = Path(directory)
        binary = work / "discodle"
        go("build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", str(binary), PROGRAM)
        licenses = notices()
        package = work / "discodle.kpkg"
        # KPM v2: gzip-compressed tar with manifest at the root. Explicitly
        # allowlist all inputs; never archive local config, caches or secrets.
        with package.open("wb") as out, gzip.GzipFile(filename="", mode="wb", fileobj=out, mtime=0) as gz:
            with tarfile.open(fileobj=gz, mode="w", format=tarfile.USTAR_FORMAT) as archive:
                for name in HOOKS:
                    put(archive, name, source("package", name))
                put(archive, "discodle", binary.read_bytes())
                for name in ASSETS:
                    put(archive, "assets/" + name, source("assets", name))
                put(archive, "assets/DEPENDENCIES.txt", licenses)

        digest = hashlib.sha256(package.read_bytes()).hexdigest()
        installer = work / INSTALLER
        installer.write_bytes(source("package", INSTALLER).replace(b"@SHA256@", digest.encode()))
        files = (package, installer, *exports(work, package, installer), *repository(work, package))
        for file in files:
            destination = DIST / file.relative_to(work)
            destination.parent.mkdir(parents=True, exist_ok=True)
            file.replace(destination)
        print(f"{package.name}  SHA-256 {digest}")
        print(f"Ready in {DIST}: {', '.join(file.name for file in files)}")


if __name__ == "__main__":
    main()
