#!/bin/sh
# Fresh installation, CLI upgrade and the fixed in-app update operation.
set -eu
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
fail() { echo "$*" >&2; exit 1; }
for tool in apk curl jsonfilter sha256sum; do
 command -v "$tool" >/dev/null || fail "Requires OpenWrt with $tool"
done
arch=$(sed -n "s/^DISTRIB_ARCH='\\([^']*\\)'$/\\1/p" /etc/openwrt_release)
case "$arch" in aarch64_*) ;; *) fail "No RouterKVM package for $arch";; esac
case "$arch" in *[!a-zA-Z0-9_-]*) fail "Invalid architecture";; esac
repo=srt54558/routerkvm
download() { curl -q --proto '=https' --proto-redir '=https' -fsSL --max-time 60 --max-filesize "$1" "$2" -o "$3"; }
work=$(mktemp -d /tmp/routerkvm.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
cd "$work"
download 524288 "https://api.github.com/repos/$repo/releases/latest" release.json
tag=$(jsonfilter -i release.json -e '@.tag_name')
echo "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$' || fail "Invalid release"
case "$tag" in *[!v0-9.r-]*) fail "Invalid release";; esac
version=${tag#v}
pkg=routerkvm_${version}_${arch}.apk
jsonfilter -i release.json -e '@.assets[*].name' | grep -Fxq "$pkg" || fail "No $tag package for $arch"
case "${1:-}" in
 --latest) echo "$version"; exit 0;;
 --update) [ "$version" = "$2" ] || fail "Release changed. Check again.";;
 --dry-run|'') ;;
 *) fail "Unknown operation";;
esac
[ "$(id -u)" = 0 ] || fail "Run as root"
[ ! -e /etc/init.d/jetkvm-flint ] || fail "Migrate the legacy pilot first"
base="https://github.com/$repo/releases/download/$tag"
mkdir keys
download 4096 "$base/jetkvm-local.rsa.pub" keys/jetkvm-local.rsa.pub
echo '736fa45ee017295125ec858cbda59e5110c60c8f37384e5353cac818517a4340  keys/jetkvm-local.rsa.pub' | sha256sum -c -
download 33554432 "$base/$pkg" "$work/$pkg"
package() { apk --no-network --repositories-file /dev/null --keys-dir "$work/keys" "$@"; }
package verify "$work/$pkg"
if package info -e "routerkvm=$version" >/dev/null; then echo "RouterKVM $version already installed"; exit 0; fi
plan=$(package add --simulate "$work/$pkg" 2>&1) || fail "APK simulation failed"
echo "$plan"
action=Installing
if package info -e routerkvm >/dev/null; then action=Upgrading; fi
[ "${1:-}" != --update ] || [ "$action" = Upgrading ] || fail "Expected existing RouterKVM"
echo "$plan" | awk -v a="$action" -v v="$version" '
/^\([0-9]+\/[0-9]+\)/ {
 n++
 if ($1!="(1/1)" || $2!=a || $3!="routerkvm") exit 1
 if (a=="Installing" && $4!="(" v ")") exit 1
 if (a=="Upgrading" && ($5!="->" || $6!=v ")")) exit 1
}
END {if (n!=1) exit 1}' || fail "Refusing unexpected package transaction"
[ "${1:-}" != --dry-run ] || exit 0
package add "$work/$pkg"
echo "RouterKVM $version installed"
cfg=/opt/routerkvm/config
echo "Open https://$(jsonfilter -i "$cfg/platform.json" -e '@.managementAddress')"
if [ "$action" = Installing ] && [ -f "$cfg/first-login.txt" ]; then
 echo "Read your initial password with: cat $cfg/first-login.txt"
fi
