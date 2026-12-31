#!/bin/bash
# Official APKv3 host compiler; no Docker, router shell or firmware image required.
# Run after build.sh. The signing key remains on the Mac; no global trust changes.
set -euo pipefail
cd "$(dirname "$0")/../.."
repo="$PWD"; out="$repo/.flint-build"; version=$(cat ports/openwrt/VERSION); arch="${ARCH:-aarch64_cortex-a53}"
[[ $arch =~ ^aarch64_[a-z0-9_-]+$ ]]
apk="${APK_TOOL:-$out/apk/build/src/apk}"
froot="${FAKEROOT_TOOL:-$out/fakeroot/fakeroot/2.1.4/bin/fakeroot}"
[ -x "$apk" ] && [ -x "$froot" ] && [ -s "$out/release.tar.gz" ]
case "$version" in *[!0-9a-zA-Z.+_~-]*|'') echo invalid-version >&2; exit 1;; esac
stage=$(mktemp -d "$out/pkg.XXXXXXXX"); trap 'rm -rf "$stage"' EXIT
pkg="${ROUTERKVM_RELEASE_DIR:-$repo/../Packages}"
keys="${ROUTERKVM_SIGNING_DIR:-$repo/../.flint-package-signing}"; umask 077
# Signing a local candidate must never provision/replace production trust.
# Generate the distribution key as a separate explicit operation.
[ -s "$keys/jetkvm-local.rsa" ] || { echo "Missing distributor signing key; nothing was created." >&2; exit 1; }
openssl rsa -in "$keys/jetkvm-local.rsa" -pubout -out "$stage/public.pem" 2>/dev/null
pinned=$(sed -n "s/^echo '\([0-9a-f]\{64\}\)  keys\/jetkvm-local.rsa.pub'.*/\1/p" install.sh)
actual=$(shasum -a 256 "$stage/public.pem" | cut -d' ' -f1)
[ -n "$pinned" ] && [ "$actual" = "$pinned" ] || { echo "Signing key does not match installer pin" >&2; exit 1; }
mkdir -p "$pkg"
if [ -e "$pkg/jetkvm-local.rsa.pub" ]; then
 cmp -s "$stage/public.pem" "$pkg/jetkvm-local.rsa.pub" || { echo "Refusing to overwrite a different release key" >&2; exit 1; }
fi
mkdir -p "$stage/root/opt/routerkvm" "$stage/root/etc/init.d" "$stage/ids" "$stage/keys"
tar xzf "$out/release.tar.gz" -C "$stage/root/opt/routerkvm"
# Inspect the actual ELF extracted from this payload. Never package a stale
# standalone pilot binary, wrong architecture, or local development revision.
govar="${GO_TOOL:-go}"
"$govar" version -m "$stage/root/opt/routerkvm/bin/routerkvm" > "$stage/buildinfo"
grep -Eq 'path[[:space:]]+github.com/jetkvm/kvm/cmd$' "$stage/buildinfo"
grep -Eq 'mod[[:space:]]+github.com/jetkvm/kvm[[:space:]]' "$stage/buildinfo"
grep -q -- '-tags=jetkvm_openwrt,' "$stage/buildinfo"
grep -q 'routerkvm_passthrough' "$stage/buildinfo"
grep -q 'GOARCH=arm64'  "$stage/buildinfo"; grep -q 'GOOS=linux' "$stage/buildinfo"; grep -q 'CGO_ENABLED=0' "$stage/buildinfo"
grep -q "vcs.revision=$(git -C "$repo" rev-parse HEAD)" "$stage/buildinfo"
grep -q 'vcs.modified=false' "$stage/buildinfo"
# Package manager, not a bespoke rm script, owns the installed program files.
# Package only fixed application binaries/assets/init script, never keys/config.
cd "$stage/root/opt/routerkvm"
cp routerkvm.init "$stage/root/etc/init.d/routerkvm"
rm -f routerkvm.init SHA256SUMS
cp "$repo/LICENSE" LICENSE

find "$stage/root" -type d -exec chmod 755 {} +
find "$stage/root" -type f -exec chmod 644 {} +
chmod 755 install.sh bin/* "$stage/root/etc/init.d/routerkvm"
cp "$stage/public.pem" "$stage/keys/jetkvm-local.rsa.pub"
cat > "$stage/pre-deinstall" <<'REMOVE'
#!/bin/sh
# Stop and disable ONLY this viewer. No router networking, firmware or user data.
if [ -x /etc/init.d/routerkvm ]; then
 /etc/init.d/routerkvm stop || exit 1
 /etc/init.d/routerkvm disable || exit 1
fi
REMOVE
cd "$repo"
wrap=("$froot"); if [ "$(uname -s)" = Darwin ]; then fd="$(cd "$(dirname "$froot")/.." && pwd)"; wrap+=(-l "$fd/lib/libfakeroot-0.dylib" -f "$fd/bin/faked"); fi
# Use an empty ID database under fakeroot: package file owners resolve to
# Linux root:root rather than the host computer's user/group.
name="routerkvm_${version}_${arch}.apk"
SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-0}" "${wrap[@]}" "$apk" --root "$stage/ids" mkpkg --files "$stage/root" --xattrs=no --rootnode=no \
 --info "name:routerkvm" --info "version:$version" --info "arch:$arch" \
 --info "license:GPL-2.0-only" --info "origin:routerkvm" --info "description:RouterKVM local HDMI console for OpenWrt" \
 --info "url:https://github.com/srt54558/routerkvm" --script "pre-deinstall:$stage/pre-deinstall" \
 --script "post-install:$repo/ports/openwrt/post-install.sh" --script "post-upgrade:$repo/ports/openwrt/post-upgrade.sh" \
 --sign "$keys/jetkvm-local.rsa" --output "$stage/$name"
"$apk" --keys-dir "$stage/keys" verify "$stage/$name"
"$apk" adbdump "$stage/$name" > "$stage/metadata"
python3 - "$stage/metadata" "$arch" <<'PY'
import re,sys
s=open(sys.argv[1]).read()
assert ('arch: '+sys.argv[2]) in s and 'name: routerkvm' in s
assert all(x=='root' for x in re.findall(r'^\s+(?:user|group): (\S+)',s,re.M))
assert not re.search(r'^\s+mode: [2467][0-7]{3}',s,re.M)
for bad in ('server.key','password.txt','password.bcrypt','password.sha256','/etc/config/','firmware.bin','.ko'):
 assert bad not in s,bad
PY
if [ -e "$pkg/$name" ] && ! cmp -s "$stage/$name" "$pkg/$name"; then
 echo "Refusing to overwrite an existing differently signed release: $name" >&2; exit 1
fi
if [ ! -e "$pkg/jetkvm-local.rsa.pub" ]; then cp "$stage/public.pem" "$pkg/jetkvm-local.rsa.pub"; fi
mv "$stage/$name" "$pkg/$name"; chmod 644 "$pkg/$name" "$pkg/jetkvm-local.rsa.pub"; (cd "$pkg"; shasum -a 256 "$name" > "$name.sha256"); echo "Signed and verified: $pkg/$name"

