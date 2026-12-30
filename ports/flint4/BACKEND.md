# Native OpenWrt backend profile

This is a build target of the regular JetKVM Go application, not the Rockchip OS
image. `cmd/main_openwrt.go` selects the procd/USB privilege split. The web
child (unprivileged, after inheriting the interface-bound socket) starts
`github.com/jetkvm/kvm.Main`, which for this build registers the *actual*
appliance's local Gin handlers. The original RV1106 target remains the default
and uses the exact same extracted files. No API/request proxy, virtual machine,
container, subprocess transcoder, or Go interpreter is involved.

## Shared original code vs platform adapters

| Area | Source and behavior |
|---|---|
| Local login, logout, device, setup-status | `web_local_core.go` is extracted from upstream `web.go` and registered for **both** profiles. Stock JSON responses, UUID token, TLS `__Secure-authToken` Strict/HttpOnly cookie. `ratelimit.go` is unchanged upstream bcrypt and IP-based limiter. Stock semantics: fresh login supersedes the last login; multiple tabs with the same valid cookie can share video. |
| Local session lifecycle | `local_auth_core.go` shares upstream token/idle/activity and session-timeout methods from `local_auth_timeout.go`. The kept-open MJPEG stream rechecks token validity. Restart does not resurrect bearer tokens on the OpenWrt build. |
| App state | `config_local_store.go` uses the real upstream atomic JSON save, fsync, rename, and directory-sync path. The profile only persists supported app-owned settings, not router settings, bearer tokens or the bcrypt verifier. Invalid config fails closed. |
| Boot and runtime | OpenWrt owns boot; root package applies the original Go memory/GC limits. procd replaces the appliance supervisor. Stock networking, device clocks, watchdog, shell, OTA, USB gadget, GPIO, cloud account, WebRTC signaling and Rockchip encoder **aren't compiled into this profile**. There are deliberately no fake successful device-management APIs. |
| Media | Existing narrow USB broker opens only the UGREEN device and drops the parser's privileges. `/flint/open`, `/flint/stop`, `/flint/video.mjpeg` implement revocable, cookie-bound views. The browser receives the card's JPEGs byte-for-byte, with one reader for all viewers, bounded queues and per-frame deadlines. `/flint/status` has actual frame/byte totals. |
| Local metadata/RPC | `/flint/platform` is authenticated and distinguishes OpenWrt system and ported app. `/flint/rpc` is a same-origin cookie session transport using the stock JSON-RPC envelope, for supported metadata and the upstream local-session-timeout handlers. It is not the appliance's bearer-token `/api/rpc`; that optional API and unsafe methods are unregistered. |

**Scope:** this does not put Rockchip's whole operating system on an OpenWrt
router, nor qualify every appliance feature. It ports the console backend core
and capture path with explicit feature boundaries. No BIOS HID/boot media is
claimed. The native UVC descriptor-advertised quality/resolution controls are
not exposed as adjustable until qualified on the actual device.

### Build and test (Mac/off-router)

```sh
tags=jetkvm_openwrt,nomsgpack,netgo,osusergo
go test -race -count=1 -tags "$tags" . ./ports/flint4/service
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go vet -tags "$tags" ./cmd ./ports/flint4/service .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags "$tags" -trimpath \
  -ldflags="-s -w -X github.com/jetkvm/kvm.ProfileRevision=$(git rev-parse HEAD)" \
  -o .flint-build/bin/jetkvm-flint ./cmd
go build -trimpath -o .flint-build/bin/flint-hash-mac ./cmd/flint-password-hash
```

Old pilot API routes that managed login/session have been **removed**, not
layered under the official code. `go list -deps -tags "$tags" ./cmd` can verify
the source-level boundary on a Linux/arm64 target. The test suite checks the
original login/status/device responses, session retirement and active-stream
revocation, rollback-safe local setting serialization, forbidden hardware
operations, management filtering, explicit viewer leases and byte integrity.

### Files for an authorized install/upgrade

The TLS certificate, key, LAN endpoint and local password stay the same.
Provision the bcrypt verifier **off the router** with the stdin-only helper;
never pass a password through command arguments, a URL or shell tracing.
The one-time pilot migration verifies the Mac's existing generated password
matches the pilot's stored digest before changing the program. Keep the old
digest if retaining a rollback to the pilot.

* `/opt/jetkvm-flint/config`: root-owned, not writable by the HTTP user.
* `server.crt`, `server.key`, `password.bcrypt`: provisioning under that
  directory. Key and bcrypt verifier readable by the dedicated web group only.
* `userdata/`: dedicated web UID:GID 64183:64183, mode 0700, for
  `kvm_config.json` only. No access to router/network config.
* Numeric UID 64184 remains the narrowly scoped USB parser. Only the local USB
  broker and interface-binding launcher need root. No web request executes a
  privileged appliance command.

Only the installer/deployment owner should install after an authorized gate;
any local static analysis, binary build or test here makes **no router changes**.
