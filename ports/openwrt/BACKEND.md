# RouterKVM backend

The release builds the shared Go command with jetkvm_openwrt and routerkvm_passthrough. The package contains two ARM64 executables and the device UI. The release dependency gate excludes Go JPEG, PNG, GIF and drawing libraries. The adapter produces compressed frames. The USB helper assembles them, and the hub checks framing and dimensions without decoding pixels. The browser decodes, scales, crops and recognizes text. Capture is demand-driven and shared. No video files are written.

The root broker opens the supported USB device. The launcher binds HTTPS to the management interface. The web service and USB capture helper use separate unprivileged identities. Only the dedicated app state directory is writable by the web identity. Platform provisioning is confined to /opt/routerkvm/config. MQTT can be configured in the app; root-managed legacy settings are imported only if an app-owned config is absent. Fresh installs generate platform.json locally.

## Access

- Browser sessions use HTTPS, app login and same-origin mutations. Session endpoints include /flint/platform, /flint/rpc, /flint/capture-modes, /flint/screenshot.jpg and /flint/status. The browser feature manifest limits what the UI offers. The server independently checks requests.
- Bearer tokens are managed in Access. Legacy tokens remain view-only; new or explicitly reauthorized grants restrict operations by scope and target. See [roles, MCP and TOTP](API-SCOPES.md). `/api/screenshot` sends the original frame; use the computer’s dedicated HTTPS address and select a monitor with `X-RouterKVM-Monitor`. A conflicting `X-RouterKVM-Target` is refused; tokens must cover the selected target. Secondary monitor coordinates are not automatically calibrated for target input. Protected HTTP endpoints do not treat an owner cookie as an API token.
- VNC requires a separate password and an explicit enable action. Use an SSH tunnel such as `ssh -N -L 15900:127.0.0.1:5900 router`. Connect a VeNCrypt X509Plain and Tight JPEG capable viewer to local port 15900. Check the certificate against the HTTPS certificate. Input, clipboard, raw framebuffer fallback and unencrypted VNC are unavailable.
- Set `"mdns": true` in platform.json and restart only /etc/init.d/routerkvm to advertise the compatible DNS-SD service on the management LAN. Omit the field to disable discovery. See [MQTT](MQTT.md) for Home Assistant.

## Testing

The build runs native VNC tests, race tests for the router profile and service, and ARM64 vet. Set ROUTERKVM_BROWSER_GATE=1 or ROUTERKVM_TOOLS_BROWSER_GATE=1 for the optional local browser fixtures. The live verify-console.cjs --live test requires the target URL and local access files. It signs in, replaces an existing browser login, opens the actual stream and signs out. Run only on an idle unit.
