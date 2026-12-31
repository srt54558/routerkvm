# Developing RouterKVM

Keep the original Go module and Git history so JetKVM changes can be merged. Router-specific code lives here and in [ui/src/routerkvm](../../ui/src/routerkvm). The original /flint/ HTTP paths remain compatible with earlier clients.

## Build

From the repository root on macOS, use Go, Node/npm, Python 3, clang and ld.lld. For signed builds also install apk-tools v3 and fakeroot. Set APK_TOOL and FAKEROOT_TOOL to their absolute executable paths.

```sh
ports/openwrt/build.sh
ARCH=aarch64_cortex-a53 ports/openwrt/package-apk.sh
```

The build runs the RPC inventory, image dependency check, race tests and ARM64 vet. The optional browser tests use the synthetic capture fixture. Set ROUTERKVM_BROWSER_GATE=1 or ROUTERKVM_TOOLS_BROWSER_GATE=1 for those tests. A live test requires explicit ROUTERKVM_URL, ROUTERKVM_CERT and ROUTERKVM_PASSWORD_FILE values and replaces the existing login.

For a private candidate set `ROUTERKVM_RELEASE_DIR` to an isolated directory; public release assets are not uploaded by the build. The existing distributor signing key under `ROUTERKVM_SIGNING_DIR` (default: the sibling .flint-package-signing directory) must match the public-key hash pinned by install.sh. The packager will not mint a replacement key, change machine trust, or overwrite a conflicting release key.

Sign only a clean revision. VERSION supplies the APK version and console version. Use the exact DISTRIB_ARCH from the target firmware. The current toolchain produces Linux ARM64 executables only. Changing the APK architecture label cannot port a driver to another CPU.

Publish the APK, .sha256 and jetkvm-local.rsa.pub from ../Packages under a stable GitHub release named v followed by VERSION. The private key stays outside the repository. Independent distributors must change the repository and public key digest in [install.sh](../../install.sh) before packaging, and update the install URL. The installer uses a temporary key directory. Use `sh install.sh --dry-run` for signature and solver checks.

## Add hardware

- **Router** — add a board mapping in [hardware](hardware). The model comes from /tmp/sysinfo/model. Generic boards retain their own model and use br-lan. Bootstrap discovers the management IP and prefix. Keep site-specific addresses out of the package.
- **Capture card** — register an exact USB ID and its bulk MJPEG settings in [hardware](hardware). Add the ARM64 helper under capture/DRIVER/main.c. The build packages it as DRIVER-capture. Keep vendor-specific negotiation in the helper. The broker supplies only a validated device on fd 3 and format, frame and interval arguments. Write the negotiated interval after a 0xffffffff marker, then length-prefixed JPEGs, all integers big-endian uint32. Other transports need a matching parser and broker implementation.
- **Tests** — add a descriptor fixture and mode tests, including wrong IDs, unplug and recovery. Verify actual FPS and idle capture shutdown on hardware before marking it tested. Select a registered adapter using captureUsb in /opt/routerkvm/config/platform.json and restart the app. The first registered profile is the fresh-install default.

## Merge JetKVM updates

RouterKVM tracks main. JetKVM develops on dev. Add the remote once with `git remote add upstream https://github.com/jetkvm/kvm.git` if missing.

```sh
git switch main
git pull --ff-only origin main
git fetch upstream dev
git switch -c sync/jetkvm-$(git rev-parse --short upstream/dev)
git merge --no-ff --no-commit upstream/dev
```

Resolve any conflicts and stage the resolutions, or run `git merge --abort`. Then refresh the reviewed baseline and run the checks.

```sh
git rev-parse upstream/dev > ports/openwrt/UPSTREAM
git add ports/openwrt/UPSTREAM
ports/openwrt/build.sh
```

Review new or removed RPCs in check-capabilities.py. Keep router administration and unsupported device features disabled. After the build passes, commit the merge and merge the sync branch into main with its history intact. Avoid squashing upstream merges so Git remembers which changes were integrated.
