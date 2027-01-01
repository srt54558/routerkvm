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

Local device metadata identifies the RouterKVM installation; getVideoState, current captures and exposed target operations use the bound target. No global installation administration, unscoped cross-target queries or router shell is added to the per-target bearer API. Existing owner-session settings stay separate. Input actions retain their original scope, hardware, local-approval and monitor restrictions; listing a tool does not prove a bridge is plugged in. An unpaired target may be set up and queried for metadata; it never falls back to another computer's capture or input.
