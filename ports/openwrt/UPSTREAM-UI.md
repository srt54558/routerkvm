# Upstream-first porting notes

Pinned comparison: upstream d2d243f → T3 9257d31 → r5 2dc9e3f.
To reproduce the last step: `git diff --stat 9257d31 2dc9e3f -- ui/src`.
An upstream file left in the tree does not mean its feature is routed, enabled or hardware-qualified.

## Decision rule

1. Start at the original on-device route, its component/hook, and its original RPC contract.
2. Keep the route and component when the job is the same. Inject a narrow platform transport or capabilities at its existing seam, rather than a second panel that imitates it.
3. For new router-only concepts such as a target profile or HA camera publishing, use the same settings drill-down, SettingsSection/SettingsItem, Popover, ConfirmDialog, Select, Switch, Button and InlineError as upstream. Keep diagnostics/advanced options out of the default console.
4. Distinct authorization, evidence of physical input, hardware/software ownership, app-only power/recovery boundaries, or non-WebRTC media may need a distinct adapter. Do not copy upstream credentials, OTA, host network administration, or HID permission semantics mechanically.
5. In both device and OpenWrt builds, test existing interactions, actual success/failure states, authorization and clean shutdown. Capture fresh synthetic-fixture screenshots at desktop and phone sizes; inspect them visually. No private HDMI screenshot required or permitted in the UX evidence.
6. For upstream sync, use `compare-surfaces.py` and git's regular three-way merge. No global class overrides, substitute design library, cookie/password bypass, extra service or silent API elevation.

## r5 change inventory, grouped by the upstream owner

| r5 UI path(s) in ui/src | Owner / reason |
| --- | --- |
| components/ActionBar.tsx, InfoBar.tsx, WebRTCVideo.tsx | Original device toolbar, connection info, video frame; register capabilities and adapt media, do not append another toolbar. |
| components/AgentAccessSection.tsx, AgentAccessSettings.tsx | Extend existing token list, create/edit and permission controls; do not make a separate token-management screen. |
| components/FlowPage.tsx, routes/login-local.tsx, routerkvm/Brand.tsx | Original login/setup shell and inputs; adjust product/illustration only. |
| components/OcrOverlay.tsx, routerkvm/ocr-frame.ts | Same upstream OCR and crop flow; abstract displayed source and geometry so canvas and video are interchangeable. |
| components/sidebar/connectionStats.tsx | Original stats drawer; show actual capture, transport and render counters, never invent RTP metrics. |
| hooks/useAppNavigation.ts, hooks/useHidRpc.ts, hooks/useKeyboard.ts | Original device navigation, input mappings and session control with router-adapter eligibility and ownership checks. |
| main.tsx, routerkvm/profile.json, routerkvm/transport.ts | Explicit router route/capability registry; top-level pages load through original routes, unsupported operations must also fail at backend. |
| routerkvm/AudioPreferences.tsx, HdmiAudio.tsx | Original HostMediaPopover for user-facing playback controls; separate PCM transport/lifecycle is needed because input is UAC1, not a WebRTC audio track. Transport events must update actual mute/error state. |
| routerkvm/FrameHistory.tsx, crashWatch.ts | Router-only optional history; opt-in, source scoped, secondary popover and forget on expiry. |
| routerkvm/HomeIntegrationSettings.tsx | Original MQTT page for broker/test/save flow. Only HA camera, entities and target-power policy need RouterKVM-specific settings. |
| routerkvm/InputReview.tsx, ManualInput.tsx, hid-sequences.ts, manual-hid.ts | Keep explicit human possession/review/kill fences for serial HID; use original AgentOverlay, dialogs, virtual keyboard, typing/paste and macro editor for common interactions. |
| routerkvm/LocalSecurity.tsx | Router-specific TOTP, recovery and redacted events belong in original Access settings rows/detail dialogs. |
| routerkvm/MjpegSurface.tsx, LegacyMjpegSurface.tsx, jpeg.worker.ts | Actual websocket/JPEG presentation and legacy multipart fallback. This replaces Rockchip/WebRTC media transport only, not the console UI. |
| routerkvm/RouterKVMCaptureModes.tsx, routes/devices.$id.settings.video.tsx | Real UVC enumeration and negotiation in the original Video settings page using the upstream Select. |
| routerkvm/TargetRecovery.tsx, TargetSettings.tsx, target-selection.ts | Multi-target profiles and physical-port pairings have no direct appliance equivalent; use native settings routes, selectors and per-action confirmation. |
| routes/devices.$id.settings.access._index.tsx, devices.$id.settings.access.vnc.tsx | Original Access and VNC pages; view-only tunneled VNC remains optional. |
| routes/devices.$id.settings.general._index.tsx | Original general settings hierarchy; link to focused editor, not full raw form inline. |

Adjacent earlier-port debt addressed here: diagnostics use the native SettingsPageHeader, SettingsSection, SettingsItem, InfoRow, LinkButton and Button; detailed values and request metadata are secondary. RouterKVM package updates retain the app-only updater but use ConfirmDialog, not browser confirm. Keep built-in board download/firmware and network controls off this router profile.

## Shared backend boundary

Both targets share the original macro model, validation, normalized atomic save and deletion notifications data. Each target retains its RPC input decoding constraints and notification sink. The OpenWrt profile strictly rejects invalid hardware chords and does not send keys when saving. Both MCP targets now share method signature formatting and JSON method-result serialization; method tables and target/monitor grants stay separate. Do not use shared formatting as an excuse to broaden the dispatch allowlist.
