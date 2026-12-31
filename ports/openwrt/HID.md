# Manual CH9329 keyboard and pointer (fixture-qualified; not yet physically qualified)

**Do not enable on an unpaired device.** A UGREEN HDMI cable identifies no computer. Each target profile must pair its capture source and serial HID bridge deliberately, by USB port topology (port chain + interface + VID/PID + serial when available). Neither device ordering nor a matching VID/PID is sufficient. Moving a cable requires explicit re-pairing. An indistinguishable no-serial replacement at the same physical connector cannot be detected by software: check cabling before taking control. Only an authenticated user in the live console can open the input session. The user must click **Take control**; each slot is view-only until then. Shift+Esc, browser blur/hidden, logout, mapping changes, socket close, device loss and timeout retire the session. A disconnect after an ambiguous report cannot prove the target released a key: return to view-only, check the target, reconnect manually and require a neutral keyboard/mouse ACK before accepting input.

## Physical connection and compatibility

| Bridge | Host side (Flint) | Target side (M6) | Status |
| --- | --- | --- | --- |
| CH340/CH341 USB serial + CH9329 binary mode | Existing ch341 driver exposing a tty on allowlisted 1a86:7523 or 1a86:5523 | CH9329 USB data plug | Implemented, offline tested; actual ordered module pending. A CH340 alone is not HID. |
| Other UARTs driving CH9329 | Not allowlisted; identify and qualify first | CH9329 USB | Protocol reusable; not automatically trusted. |
| Linux gadget / Pi / ESP32 | Separate device backend required | OTG-capable USB peripheral | Not implemented here. |
| Ordinary USB-A–A cable, passive hub, virtual storage | None | None | Not a serial-to-HID bridge; no disk emulation by CH9329. |

Verify module markings, direction, voltage levels and isolated power arrangement against seller/manufacturer documentation; two 5V rails must not be joined. Do not trust generic board/connector appearances. No kernel changes, module install, EEPROM configuration, raw UART passthrough, identity rewriting, role changes or reset. Boards must already use **binary packet mode, address 0, 9600 8N1**. A board configured differently must be separately identified; do not spray probe traffic at other serial devices. Passive sysfs inventory includes possible serial bridges, not confirmation of target presence. Physical target-side USB enumeration comes from the CH9329 GET_INFO response.

## Implementation and policy

* Source: [WCH serial protocol §§2.2.1,2.2.2,2.2.4,2.2.5](https://www.wch.cn/uploads/file/20190508/1557278355473027.pdf). Only probe-info and keyboard/pointer commands. Validate magic, address, command, byte count, checksum and command result. 250 ms response deadline. Never replay a key, button or relative motion after lost ACK. A positive serial ACK is not proof of action in a particular OS/UEFI application.
* The root broker opens only a pinned CH340 tty character node, checks kernel identity against its sysfs dev number before using it and enforces exclusive ownership. A dedicated unprivileged child receives the open fd, speaks limited-length reports (never arbitrary UART from the web), validates every acknowledgment and attempts neutral state on exit. No payload logging.
* The original JetKVM keyboard map, HID report encoders, macro and virtual keyboard components feed an authenticated same-origin manual WebSocket; 6 regular keys plus modifiers, 3 mouse buttons, vertical wheel; 15-bit absolute coordinates convert to 12-bit CH9329 values. Relative report backend exists; unsupported report types are refused explicitly. One owner per physical bridge. Missing target-profile resolution fails closed.
* Explicit local control only. Preboot key helper and masked US-layout ASCII typing are bounded, cancelable and require an operator; no automatic terminal, bulk file transfer, vendor impersonation, stealth behavior or generic command execution. USB storage, horizontal tilt, HDMI audio, capture power switching and target OS services are independent of this bridge.
* Integration: attach service app.hidBinding to validated target profile store. Validate logical slot against the video monitor target before enabling UI control. Do not unlock a cross-target/global default based on a connected adapter. GET /routerkvm/hid/adapters only enumerates existing tty candidates and does not open them.

## Acceptance once the ordered hardware arrives

1. Confirm power/backfeed safety first; identify CH340 on Flint, CH9329 on M6. Verify stock driver without changing firmware. Verify readable physical topology and no ambiguous match.
2. With no viewer or before consent: no serial open and no input. Explicitly pair correct target in Settings. Disconnect each half separately: stale binding/target must not show working input. Probe and both neutral reports must get real acknowledgments.
3. Human-approved non-destructive test: UEFI or disposable input screen, arrows, F keys, modifiers, rollover and releases, pointer corners including letterboxing, scroll, Virtual Keyboard, one short macro and cancel. Check short bounded BIOS-key taps, explicit stop, chosen host keyboard layout, masked paste using **non-secret** sample. Test offered modes/CH9329 firmware and target LED response; never infer BIOS success from a library call.
4. Revoke login, close tab, blur, pause/stop, detach cable mid-key and unplug/replug with two identical USB IDs. Prove release and fail-closed on missing ACK, wrong target never moves/receives input. Test accidental retarget and same-slot duplicate viewer denial; no hidden reconnect and no auto-replay.
5. No claims of physical support until these pass. Never use live credentials in tests. No router reboot, target wake or power cycle for qualification without explicit permission.

## Scoped token input review

Input-scope tokens can request **one** navigation key or one pointer click/move on a paired slot's active primary monitor. The management console shows the token label, target and normalized intent; no input is transmitted until a logged-in person accepts that exact nonce. Reject, timeout, revoke, change slot, geometry or device binding: fail closed. Browser control is exclusive; no taking control from a person. Pending requests have a 25-second window, at most one per slot and eight per installation. No repeat loops, arbitrary text, shell commands or file injection through this endpoint. A full app token is not root or consent to physical operations. Return says whether the bridge acknowledged, not whether a target application completed an action.

Shared integration must populate app.hidScene(slot, monitor) with verified physical bridge binding, current registry generation and fresh dimensions of the actual selected monitor (not a global unrelated hub). A missing or ambiguous scene prevents input. Connect releaseReviewedInput(tokenID) to grant revocation and the agent kill switch (empty = all) and map reviewedMethods to scoped API/MCP actions. Never expose a separate raw UART path. All qualification here used mocks.
