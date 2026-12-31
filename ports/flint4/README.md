# RouterKVM for GL.iNet OpenWrt

This package runs the JetKVM local console with a router-specific capture and access backend. The qualified system is the GL-BE14000 (Flint 4), OpenWrt APK architecture `aarch64_cortex-a53`, with the UGREEN 25854 USB capture adapter (`1de1:f105`). Other ARM64 GL.iNet models need compatible USB host support, procd, APK v3 and a matching package architecture. An APK cannot be installed by opkg.

## Install

Build and sign on the Mac. Use Node/npm, Go, clang, ld.lld, Python 3, OpenSSL, apk-tools v3 and fakeroot. Set APK_TOOL and FAKEROOT_TOOL if they live outside the build directory.

```sh
ports/flint4/build.sh
ports/flint4/package-apk.sh
```

Sign from a clean Git revision. The APK, SHA-256 file and public key appear in the sibling Packages directory. Keep the signing private key on the build host. Check the router's architecture with `apk --print-arch`. Verify the checksum and public key against your own trusted build before transferring the APK to /tmp and just its public key to a private /tmp/routerkvm-keys directory on the router. Run as root on the router.

```sh
apk --no-network --repositories-file /dev/null --keys-dir /tmp/routerkvm-keys add /tmp/routerkvm_0.5.13-r3_aarch64_cortex-a53.apk
/etc/init.d/routerkvm status
cat /opt/routerkvm/config/first-login.txt
```

First install uses the single private IPv4 address on br-lan, HTTPS port 9443 and numeric service IDs 64183 and 64184. It generates an independent TLS key, self-signed certificate and random app password. Check the certificate fingerprint against config/server.crt obtained over SSH. Open https://LAN-IP:9443, sign in, and set a new local password. Remove first-login.txt after rotation. The new verifier in config/userdata/identity.json takes precedence over the install seed. A Mac launcher using Flint-access/password.txt needs that local file updated separately after a password change.

Use the same APK command with a newer signed version to upgrade. `apk del routerkvm` stops and disables the app and leaves /opt/routerkvm/config in place. Protect this directory as a secret. The package does not configure firmware upgrade persistence. Back up the entire config including ownership before changing firmware.

## Existing Flint pilot

Only the original, version-locked jetkvm-flint r1 installation on the development Flint uses `upgrade-apk.sh --apply APK SHA256` from the Mac. It checks the prior build, refuses active viewers, preserves the certificate, identity and password, and retires the pilot after a pinned HTTPS check. It keeps a private rollback directory under /opt. Never restore old credentials after rotation. The older install, update, uninstall and migrate-native scripts are historical pilot tools.

## Console

- Select an advertised MJPEG mode in Video. A change requires a successful capture trial. The actual frame rate depends on the source, adapter and USB bus.
- Pause, resume, download an original JPEG or use Copy Text. English OCR runs locally in the browser with bundled worker, WASM and language data.
- Enroll a MAC address before sending Wake-on-LAN. Only the management LAN broadcast is used.
- Local password, session timeout, display name, appearance, diagnostics and app logs are available in settings. Administrator, firmware, network, shell and unsupported hardware controls are excluded.
- API/MCP and loopback VNC are opt-in under Access. See [backend](BACKEND.md) and [MQTT](MQTT.md) for boundaries and configuration.

There is no USB HID, virtual boot media, camera, audio, EDID or guest agent. The adapter supplies MJPEG only. WebRTC H.264/H.265 would require another encoded source. RouterKVM never transcodes the video.
