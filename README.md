# RouterKVM

RouterKVM brings the [JetKVM](https://github.com/jetkvm/kvm) console to OpenWrt routers, with a focus on GL.iNet. Plug an HDMI capture card into the router and open the console in your browser.

The router forwards original MJPEG frames without transcoding. The browser decodes video and runs OCR. You can also save screenshots, change capture modes, send Wake-on-LAN packets and enable read-only API, MCP, VNC or Home Assistant access.

**Hardware capabilities are explicit.** A paired CH340/CH9329 USB-to-HID bridge can supply manual keyboard/mouse control (fixture-tested; validate the real bridge before relying on BIOS access). It cannot emulate a boot drive. Without a bridge, the browser remains a viewer. VNC is a separate, optional view-only desktop-client protocol; the web console does not use it.

The expansion build adds authenticated original-frame WebSockets and browser Canvas decoding, an opt-in HDMI audio path for compatible UGREEN USB audio descriptors, target and monitor profiles, scoped agent access, optional local TOTP, and Home Assistant configuration. Each saved computer gets a dedicated KVM address; optional input, HA/MQTT, power and boot integrations are not enabled automatically. See [checklist and qualification limits](checklist.md), [target profiles](ports/openwrt/MULTI_TARGET.md), [HID](ports/openwrt/HID.md), [media](ports/openwrt/MEDIA.md), [access scopes](ports/openwrt/API-SCOPES.md), and [Home Assistant](ports/openwrt/HOME-INTEGRATIONS.md).

## Compatibility

- **Tested router** — GL.iNet Flint 4 (GL-BE14000), OpenWrt with APK, `aarch64_cortex-a53`.
- **Hardware-tested capture** — UGREEN 25854 (`1de1:f105`) for video. Other explicitly paired UVC 1.0 alternate-zero bulk MJPEG devices must pass descriptor checks; generic support is fixture-qualified, not a blanket claim for HDMI sticks.
- Other routers need a matching [release package](https://github.com/srt54558/routerkvm/releases/latest), USB host support, procd and a private IPv4 address on `br-lan`. Other models are unverified. Firmware using opkg is unsupported.

## Install

Connect HDMI to the capture card and plug it into the router. SSH into the router as root and run the [installer](install.sh).

```sh
curl -fsSL https://raw.githubusercontent.com/srt54558/routerkvm/main/install.sh -o /tmp/routerkvm-install.sh && sh /tmp/routerkvm-install.sh
```

Open the management directory printed by the installer, usually `https://<router-ip>:9443`, to name and pair each computer. New targets use DHCP by default. Launch the viewer on its own HTTPS address. See [dedicated IP setup and recovery](ports/openwrt/DEDICATED-CONSOLE.md). The console uses a self-signed certificate. Read the initial password over SSH and change it on first login.

```sh
cat /opt/routerkvm/config/first-login.txt
```

## Update or remove

In **Settings → RouterKVM → RouterKVM updates**, select **Check for updates** and then **Install update**. On older builds, rerun the install command. Only the signed RouterKVM package is upgraded. The console briefly disconnects. Router firmware and network settings are untouched.

Run `apk del routerkvm` to remove the app. Settings and credentials remain in `/opt/routerkvm/config`.

[Build, add hardware or merge upstream](ports/openwrt/README.md) · [API and VNC](ports/openwrt/BACKEND.md) · [Home Assistant](ports/openwrt/MQTT.md) · [GPLv2](LICENSE)
