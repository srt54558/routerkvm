# RouterKVM

RouterKVM brings the [JetKVM](https://github.com/jetkvm/kvm) console to OpenWrt routers, with a focus on GL.iNet. Plug an HDMI capture card into the router and open the console in your browser.

The router forwards original MJPEG frames without transcoding. The browser decodes video and runs OCR. You can also save screenshots, change capture modes, send Wake-on-LAN packets and enable read-only API, MCP, VNC or Home Assistant access.

**Currently view-only.** Keyboard, mouse and virtual boot media need additional hardware.

## Compatibility

- **Tested router** — GL.iNet Flint 4 (GL-BE14000), OpenWrt with APK, `aarch64_cortex-a53`.
- **Supported capture card** — UGREEN 25854 (`1de1:f105`).
- Other routers need a matching [release package](https://github.com/srt54558/routerkvm/releases/latest), USB host support, procd and a private IPv4 address on `br-lan`. Other models are unverified. Firmware using opkg is unsupported.

## Install

Connect HDMI to the capture card and plug it into the router. SSH into the router as root and run the [installer](install.sh).

```sh
curl -fsSL https://raw.githubusercontent.com/srt54558/routerkvm/main/install.sh -o /tmp/routerkvm-install.sh && sh /tmp/routerkvm-install.sh
```

Open the HTTPS address printed by the installer, usually `https://<router-ip>:9443`. The console uses a self-signed certificate. Read the initial password over SSH and change it on first login.

```sh
cat /opt/routerkvm/config/first-login.txt
```

## Update or remove

In **Settings → RouterKVM → RouterKVM updates**, select **Check for updates** and then **Install update**. On older builds, rerun the install command. Only the signed RouterKVM package is upgraded. The console briefly disconnects. Router firmware and network settings are untouched.

Run `apk del routerkvm` to remove the app. Settings and credentials remain in `/opt/routerkvm/config`.

[Build, add hardware or merge upstream](ports/openwrt/README.md) · [API and VNC](ports/openwrt/BACKEND.md) · [Home Assistant](ports/openwrt/MQTT.md) · [GPLv2](LICENSE)
