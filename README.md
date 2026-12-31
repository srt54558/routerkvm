# RouterKVM

Watch a computer’s HDMI output in your browser through a GL.iNet router. RouterKVM is a fork of [JetKVM](https://github.com/jetkvm/kvm). The router forwards the capture card’s original MJPEG frames. Your browser handles video decoding and text recognition.

**View-only for now.** You can take screenshots, copy text, change resolution and frame rate, and send Wake-on-LAN packets. Keyboard, mouse and virtual boot drives are not supported yet.

## Install on Flint 4

Tested with the **GL.iNet Flint 4 (GL-BE14000)** and **UGREEN 25854** HDMI capture card. This [OpenWrt APK](https://github.com/srt54558/routerkvm/releases/tag/v0.5.13-r3) requires `apk` and the `aarch64_cortex-a53` firmware architecture.

1. Connect the computer’s HDMI output to the capture card and plug the card into the router.
2. SSH into the router as root and run this block. It verifies the signing key and uses it only for this install.

```sh
(
  set -e
  grep -q "^DISTRIB_ARCH='aarch64_cortex-a53'" /etc/openwrt_release || { echo "Unsupported router architecture"; exit 1; }
  work=$(mktemp -d /tmp/routerkvm.XXXXXXXX)
  trap 'rm -rf "$work"' EXIT
  cd "$work"
  base=https://github.com/srt54558/routerkvm/releases/download/v0.5.13-r3
  pkg=routerkvm_0.5.13-r3_aarch64_cortex-a53.apk
  mkdir keys
  curl -fsSL "$base/jetkvm-local.rsa.pub" -o keys/jetkvm-local.rsa.pub
  echo '736fa45ee017295125ec858cbda59e5110c60c8f37384e5353cac818517a4340  keys/jetkvm-local.rsa.pub' | sha256sum -c -
  curl -fsSL "$base/$pkg" -o "$pkg"
  apk --no-network --repositories-file /dev/null --keys-dir "$work/keys" add "$work/$pkg"
)
```

3. Open `https://<router-LAN-IP>:9443` on your LAN. For example, use [https://192.168.8.1:9443](https://192.168.8.1:9443) if that’s your router’s address. The certificate is self-signed.
4. On a fresh install, read the initial password over SSH with `cat /opt/routerkvm/config/first-login.txt`. Sign in and change it.

## Uninstall

Run `apk del routerkvm` on the router. Your settings and credentials remain in `/opt/routerkvm/config`.

[Build and upgrade notes](ports/flint4/README.md) · [API and VNC](ports/flint4/BACKEND.md) · [Home Assistant](ports/flint4/MQTT.md) · [GPLv2](LICENSE)
