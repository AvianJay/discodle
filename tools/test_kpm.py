"""Exercise the release with ARM KPM in a disposable Linux/PRoot filesystem.

Run after tools/package.py. See docs/launcher.md for the offline test inputs.
This is a host test, not an installer. Never run it on a Kindle or as root.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile


DIST = Path(__file__).resolve().parents[1] / "dist"
KPM = "/var/local/kmc/bin/kpm"
KPM_SHA256 = "3d7a3bf779663113b0a9933ddf7e978612b8246cb87e5cf9adb68f3da82a6bae"
OLD_SHA256 = "dee86edd6c4fdb11afd5e5b02a61afa7a684bdc7c9bf226b14680810d15e403b"


def check(ok, reason):
    if not ok:
        raise RuntimeError(reason)


def tool(name):
    path = shutil.which(name)
    check(path, f"Missing tool: {name}")
    return str(Path(path).resolve())


def exercise(root, args):
    usb = root / "mnt/us"
    pkg = usb / "kmc/kpm/packages/discodle"
    docs = usb / "documents"
    entry = docs / "Discodle.sh"
    menu = usb / "extensions/discodle/menu.json"
    repo = root / "repo"
    for d in [root / "bin", root / "tmp", root / "dev", root / "lib", root / "proc",
              root / "var/local/kmc/bin", root / "var/local/kmc/lib", pkg.parent, docs, repo]:
        d.mkdir(parents=True, exist_ok=True)
    with tarfile.open(args.kpm) as archive:
        for name in ("bin/kpm", "lib/libkpm.so"):
            dst = root / "var/local/kmc" / name
            dst.write_bytes(archive.extractfile("kmc/kindlehf/" + name).read())
            dst.chmod(0o755)
    shutil.copy(tool("busybox"), root / "bin/busybox")
    for name in "sh ash cp cat mv mkdir rm rmdir sha256sum cmp".split():
        (root / "bin" / name).symlink_to("busybox")
    scanner = root / "bin/lipc-set-prop"
    scanner.write_text('#!/bin/sh\n[ "$*" = "com.lab126.scanner doFullScan 1" ] && echo scan >> /tmp/scans\n')
    scanner.chmod(0o755)
    proot = [tool("proot"), "-r", str(root), "-w", "/", "-q", tool("qemu-arm") + " -cpu cortex-a9",
             "-b", "/dev/null", "-b", "/dev/urandom", "-b", "/proc", "-b", str(args.libc.resolve()) + ":/lib"]

    def run(*argv, success=True):
        # No user profiles, inherited credentials, or raw subprocess output.
        result = subprocess.run([*proot, *argv], timeout=90, capture_output=True, stdin=subprocess.DEVNULL,
                                env={"HOME": "/", "PATH": "/bin:/usr/bin",
                                     "LD_LIBRARY_PATH": os.environ.get("LD_LIBRARY_PATH", "")})
        check((result.returncode == 0) == success, f"Unexpected result from {argv[1]}")
        return result.stdout

    def kpm(*argv, **options):
        return run(KPM, "-y", *argv, **options)

    def publish(artifact):
        manifest = json.loads((DIST / "manifest.json").read_bytes())
        with tarfile.open(artifact) as tar:
            info = json.load(tar.extractfile("manifest.json"))
        item = manifest["packages"]["discodle"]["artifacts"][0]
        if info["version"] == [0, 3, 0]:
            item.update(version=info["version"], url="previous/old.kpkg")
        target = (repo / item["url"]).resolve()
        check(repo in target.parents, "Invalid repository path")
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(artifact, target)
        (repo / "manifest.json").write_text(json.dumps(manifest))

    with tarfile.open(DIST / "discodle.kpkg") as release:
        expected = release.extractfile("scriptlets/Discodle.sh").read()
        cover = release.extractfile("assets/Discodle.jpg").read()
    check(expected.count(b"\n") >= 6 and b"\r" not in expected, "Legacy header incompatible")
    check(b"# Name: Discodle" in expected.splitlines()[:6], "Wrong display name")
    check(b"exec /var/local/kmc/bin/kpm launch discodle\n" in expected, "Not a direct KPM launch")
    marker = usb / "discodle/keep"
    marker.parent.mkdir()
    marker.write_text("synthetic")

    def installed():
        check(entry.read_bytes() == expected, "Library scriptlet missing or stale")
        check((pkg / "assets/Discodle.jpg").read_bytes() == cover, "Wrong cover")
        check((pkg / "discodle").stat().st_mode & 0o111, "Program not executable")
        check((root / "tmp/scans").is_file(), "No Library rescan requested")
        check(marker.read_text() == "synthetic", "Private data directory changed")

    publish(args.previous)
    kpm("add-repo", "file:///repo/manifest.json")
    # Only the private disposable test database is changed.
    kpm("remove-repo", "kindlemodding")
    kpm("install", "discodle")
    old = entry.read_bytes()
    check(old != expected and old.count(b"\n") == 5, "Previous release not installed")
    publish(DIST / "discodle.kpkg")
    kpm("upgrade")
    installed()
    check(not (pkg / "Discodle.sh").exists(), "Stale package tree; check guest libc statx support")
    print("PASS  0.3.0 -> repository upgrade, scriptlet and cover")

    entry.unlink()
    kpm("install", "discodle")
    installed()
    kpm("uninstall", "discodle")
    check(not any(p.exists() for p in (entry, menu, pkg)), "Uninstall left a managed file")
    docs.rmdir()
    kpm("install", "discodle")
    installed()
    print("PASS  repair, uninstall, fresh install with missing documents directory")

    entry.write_bytes(old)
    (root / "bin/cmp").unlink()
    kpm("install", "discodle")
    installed()
    kpm("uninstall", "discodle")
    check(not entry.exists(), "Fallback comparison failed")
    print("PASS  legacy launcher recovery and removal without cmp")

    shutil.copyfile(DIST / "discodle.kpkg", usb / "discodle.kpkg")
    shutil.copyfile(DIST / "Install-Discodle.sh", docs / "Install-Discodle.sh")
    run("/bin/sh", "/mnt/us/documents/Install-Discodle.sh")
    installed()
    entry.write_text("unrelated launcher")
    menu.write_text("custom menu")
    kpm("uninstall", "discodle")
    check(entry.read_text() == "unrelated launcher" and menu.read_text() == "custom menu",
          "Uninstall removed user files")
    kpm("install", "discodle", success=False)
    check(entry.read_text() == "unrelated launcher", "Install clobbered an unrelated launcher")
    entry.unlink()
    entry.symlink_to("../discodle/keep")
    kpm("install", "discodle", success=False)
    check(entry.is_symlink() and marker.read_text() == "synthetic", "Unsafe symlink handling")
    print("PASS  USB installer, user edits, collisions, symlink and data preservation")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for option in ("kpm", "previous", "libc"):
        parser.add_argument("--" + option, type=Path, required=True)
    args = parser.parse_args()
    check(os.uname().machine == "x86_64" and os.geteuid() != 0 and not Path("/mnt/us").exists(),
          "Use an unprivileged Linux x86-64 test host without /mnt/us")
    for path, digest in ((args.kpm, KPM_SHA256), (args.previous, OLD_SHA256)):
        check(hashlib.sha256(path.read_bytes()).hexdigest() == digest, "Wrong test input: " + path.name)
    with tempfile.TemporaryDirectory(prefix="discodle-kpm-") as scratch:
        exercise(Path(scratch), args)
