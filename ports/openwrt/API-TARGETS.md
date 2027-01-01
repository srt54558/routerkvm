# Automating a RouterKVM target

Use the **dedicated HTTPS URL of the computer**, shown in the management directory. Verify its certificate using that directory. The management address is for setup and recovery; it does not serve the target's bearer API. Tokens and token settings survive ordinary upgrades. Leave API access disabled unless needed.

On a dedicated address the native RouterKVM profile serves the existing JetKVM-compatible interfaces:

| Path | Credential | Response |
|---|---|---|
| POST /api/rpc | Bearer token | JSON-RPC 2.0, existing method results/errors |
| POST /api/mcp | Bearer token | Existing MCP initialization, discovery and scoped tool calls |
| GET /api/screenshot | Bearer token with view access | Fresh original JPEG or explicit capture-unavailable error |

Use Content-Type: application/json for POST. A browser login cookie is not a bearer credential. Native clients need not send Origin; if supplied, it must match the dedicated HTTPS host. Do not disable TLS verification.

The per-slot ingress selects the target **before** token authorization. A token must cover that slot and have the scope required by the method. Omit X-RouterKVM-Target and targetSlot: this address already identifies its computer. An explicit matching selector is accepted for clients that already send it, but conflicting or duplicate selectors are rejected. X-RouterKVM-Monitor optionally selects a paired monitor on this computer; primary (or the first configured monitor if no primary exists) is the default. Do not use query parameters on bearer URLs. Screenshots are never cropped/transcoded on the router.

Local device metadata identifies the immutable virtual KVM, not the RouterKVM installation. Media and capture state use the selected monitor. Device ID now differs from the pre-r11 installation ID; use the authenticated manager for installation identity. No token, slot, MAC, grant or broker identifier changes merely because the dedicated API now reports the target UUID. No global installation administration, unscoped cross-target queries or router shell is added to the per-target bearer API. Existing owner-session settings stay separate. Input actions retain their original scope, hardware, local-approval and monitor restrictions; listing a tool does not prove a bridge is plugged in. An unpaired target may be set up and queried for metadata; it never falls back to another computer's capture or input.


## Manager versus target administration

Issue or change credentials, their scopes, slot grants and expiry in Manager
Settings. Existing view credentials do not silently gain control. Explicit
target grants narrow on retirement; deleting the original default console
also retires legacy implicit-default credentials. A token with a wildcard
grant still needs a real active target. No manager bearer endpoint is added.
Opening another computer never changes the target a bearer call addresses.

The same grant checks apply to JSON-RPC and MCP tools. A diagnostics grant on
a target can call `getCommandAudit` for that target's bounded redacted events,
never the installation log. An integrations grant can call
`getTargetEntitySettings` and `setTargetEntitySettings` for the target and
selected monitor. The only writable data is a `features` object with the
boolean keys `alerts`, `camera`, `snapshot_button`, `wake_button` and
`mode_selectors`. A GET cannot expose MQTT credentials, other target slots,
hostnames or installation status. Enabling features requires existing private
broker setup, not an unannounced new broker or listener. A full app token on
a dedicated listener remains bound to that KVM, not to the whole router.

Manager-only legacy VNC is off by default. When explicitly enabled it serves
the original default KVM's primary source over the existing authenticated TLS
loopback tunnel, not an automatically selected active monitor or a console per
IP. Enabling or changing its password is not a per-target RPC; no additional
listener or input capability is installed. The browser does not need VNC.
