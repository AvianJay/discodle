# Launch from the Kindle Library

**Already on 0.3.0?** Close Discodle. With Wi-Fi on and the AvianJay repository registered, type `;kpm install discodle` into Kindle search. This targets only Discodle. From a Kindle terminal the equivalent is `/var/local/kmc/bin/kpm install discodle`. KPM indexes the repository during installation. If originally installed by USB, add the repository as described in the [README](../README.md) or use the updated USB ZIP.

After indexing, clear any Books-only filter and search **Library → All** or **Documents** for **Discodle**, with a panda cover. The Kindle registers scriptlets as personal documents (`PDOC`), not purchased books. The launcher is eligible to appear on Home; Kindle decides the ordering of Home and Recents. **KUALA is not required.**

## If the tile is missing

1. Check for `documents/Discodle.sh` on USB storage. `Install-Discodle.sh` is only the installer. The original 0.3.0 scriptlet had five lines, which could cause an indexing failure on older Hotfix versions. [Hotfix 2.3.1](https://github.com/KindleModding/Hotfix/releases/tag/v2.3.1) fixed that short-script problem. This is a possible cause, not a diagnosis of your Kindle.
2. Reinstall as above to restore a missing launcher. If the installer reports a conflicting file, move your custom `documents/Discodle.sh` aside first. The hook will not replace unrelated files or follow symbolic links. If a download was incomplete, use the matching USB ZIP with its checksum-checking installer.
3. If the file exists but no `.sh` tiles appear, check [scriptlet integration](https://kindlemodding.org/kindle-dev/scriptlets.html) in the installed Hotfix/KMC. KPM requests a scan after installation. Allow indexing to finish. On compatible firmware, you can request another scan from a Kindle terminal with `lipc-set-prop com.lab126.scanner doFullScan 1`. Do not edit the catalog database.
4. Try `/var/local/kmc/bin/kpm launch discodle` from a Kindle terminal. If this opens the app, the remaining issue is Library integration. For diagnostics, report firmware, Hotfix and KPM versions and whether the file and other scriptlets are visible. Do not send credentials, vault files or authentication logs.

## Lifecycle

Like [KindleModding/example_kpm_package](https://github.com/KindleModding/example_kpm_package/tree/fa4d169716d3f3f07cd2ac215002014a9b600d4b), the archive includes `scriptlets/Discodle.sh`. The [KPM hook](https://github.com/KindleModding/KPM/blob/4800e09412ceee6cc85ca924dc13fb27ba867d9b/src/install.c) checks the payload, copies the scriptlet into a staging directory on the same volume, verifies it and renames it to `/mnt/us/documents/Discodle.sh`. It verifies the destination before reporting success.

The eight-line scriptlet has LF endings and metadata in the first six lines. It executes `/var/local/kmc/bin/kpm launch discodle`, which selects the installed package directory and runs `launch.sh`. Since 0.3.7 that script starts the reader as a child and waits for it instead of replacing itself. The Library launcher kills the one process it spawned when another application starts, and that must be the shell for Discodle to [return from the Kindle browser](architecture.md#kindle-browser-hand-off-037). The optional KUALA menu is not on the Library launch path.

On upgrade KPM runs the old uninstall hook and new install hook. A leftover exact 0.3.0 launcher can also be migrated. Uninstall removes the matching launcher and optional menu, preserves edited files, and leaves `/mnt/us/discodle/` intact. KPM manages the package folder. A failed upgrade is not guaranteed to restore the previous version.

## Verification (no physical Kindle)

- The released KindleHF **KPM 0.2.4** CLI and library ran under QEMU ARM in a temporary PRoot filesystem. The 0.3.2 test used the original 0.3.0 and 0.3.1 artifacts, a local mirror of the new repository, static BusyBox and a scanner notification stub. Fresh install, missing-directory creation, repository upgrade, same-version repair, USB installer, uninstall, missing `cmp`, edited files, symlinks and preservation of a synthetic user-data marker were checked.
- Executing the installed scriptlet with `sh -l` through the ARM KPM CLI opened the packaged ARM application in a 1072 × 1448 Xvfb display without KUALA installed. The window title and exit tap were checked.
- Separate host checks compiled KindleModding's [Hotfix 2.5.0 extractor](https://github.com/KindleModding/sh_integration/tree/54c403ac2f4e3a0cc73220c3742d6b9a3ada1883) and [another upstream revision](https://github.com/KindleModding/sh_integration/tree/adb7ef5c570a25c76fd64e94837ae0f590bd3b9c) with scanner/LIPC stubs. Both generated visible `PDOC` records titled `Discodle` with the expected cover for add and update, selected the shell launch command, and requested removal on delete. This checks the metadata sent to the catalog, not a live Kindle database.

To repeat the lifecycle suite on an unprivileged x86-64 Linux host, build `dist/` first. Provide static BusyBox, PRoot, `qemu-arm` 10 and ARM hard-float glibc. Use the [KPM 0.2.4 archive](https://repo.kindlemodding.org/packages/kpm/artifacts/kpm_0.2.4_kindlehf-kindlepw2.kpkg) and [Discodle 0.3.2](https://avianjay.sbs/shits/kindle/packages/discodle/artifacts/discodle_0.3.2_kindlehf-kindlepw2.kpkg), [0.3.1](https://avianjay.sbs/shits/kindle/packages/discodle/artifacts/discodle_0.3.1_kindlehf-kindlepw2.kpkg) or [0.3.0](https://avianjay.sbs/shits/kindle/packages/discodle/artifacts/discodle_0.3.0_kindlehf-kindlepw2.kpkg). The test checks their digests and verifies the installed executable, even when the launcher is unchanged. Use only trusted local builds. PRoot is not a security sandbox.

```sh
python3 tools/test_kpm.py --kpm /path/to/kpm-0.2.4.kpkg \
  --previous /path/to/discodle-0.3.2.kpkg \
  --libc /path/to/arm-linux-gnueabihf/lib
```

The tested PRoot 5.1 setup uses Debian armhf glibc 2.31. With glibc 2.35, PRoot 5.1 failed to translate the guest `statx` call in KPM's directory cleanup. The test intentionally checks for a stale package tree. This harness limitation is separate from the Library launcher.
