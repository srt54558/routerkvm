#!/bin/bash
# Official APKv3 host compiler; no Docker, router shell or firmware image required.
# Run after build.sh. The signing key remains on the Mac; no global trust changes.
set -euo pipefail
cd "$(dirname "$0")/../.."
repo="$PWD"; out="$repo/.flint-build"; version="${VERSION:-0.5.13-r1}"; arch=aarch64_cortex-a53
apk="${APK_TOOL:-$out/apk/build/src/apk}"
froot="${FAKEROOT_TOOL:-$out/fakeroot/fakeroot/2.1.4/bin/fakeroot}"
[ -x "$apk" ] && [ -x "$froot" ] && [ -s "$out/release.tar.gz" ]
case "$version" in *[!0-9a-zA-Z.+_~-]*|'') echo invalid-version >&2; exit 1;; esac
stage=$(mktemp -d "$out/pkg.XXXXXXXX"); trap 'rm -rf "$stage"' EXIT
pkg="$repo/../Packages"; keys="$repo/../.flint-package-signing"; umask 077
mkdir -p "$pkg" "$keys"; chmod 700 "$keys"
if [ ! -e "$keys/jetkvm-local.rsa" ]; then openssl genrsa -out "$keys/jetkvm-local.rsa" 3072 >/dev/null 2>&1; fi
chmod 600 "$keys/jetkvm-local.rsa"; openssl rsa -in "$keys/jetkvm-local.rsa" -pubout -out "$pkg/jetkvm-local.rsa.pub" 2>/dev/null
mkdir -p "$stage/root/opt/jetkvm-flint" "$stage/root/etc/init.d" "$stage/ids" "$stage/keys"
tar xzf "$out/release.tar.gz" -C "$stage/root/opt/jetkvm-flint"
# Inspect the actual ELF extracted from this payload. Never package a stale
# standalone pilot binary, wrong architecture, or local development revision.
govar="${GO_TOOL:-go}"
"$govar" version -m "$stage/root/opt/jetkvm-flint/bin/jetkvm-flint" > "$stage/buildinfo"
grep -Eq 'path[[:space:]]+github.com/jetkvm/kvm/cmd$' "$stage/buildinfo"
grep -Eq 'mod[[:space:]]+github.com/jetkvm/kvm[[:space:]]' "$stage/buildinfo"
grep -q -- '-tags=jetkvm_openwrt,' "$stage/buildinfo"
grep -q 'GOARCH=arm64' "$stage/buildinfo"; grep -q 'GOOS=linux' "$stage/buildinfo"; grep -q 'CGO_ENABLED=0' "$stage/buildinfo"
grep -q "vcs.revision=$(git -C "$repo" rev-parse HEAD)" "$stage/buildinfo"
grep -q 'vcs.modified=false' "$stage/buildinfo"
# Package manager, not a bespoke rm script, owns the installed program files.
# Package only fixed application binaries/assets/init script, never keys/config.
cd "$stage/root/opt/jetkvm-flint"
cp jetkvm-flint.init "$stage/root/etc/init.d/jetkvm-flint"
rm -f uninstall.sh jetkvm-flint.init SHA256SUMS
cp "$repo/LICENSE" LICENSE
find "$stage/root" -type d -exec chmod 755 {} +
find "$stage/root" -type f -exec chmod 644 {} +
chmod 755 bin/* "$stage/root/etc/init.d/jetkvm-flint"
cp "$pkg/jetkvm-local.rsa.pub" "$stage/keys/"
cat > "$stage/pre-deinstall" <<'REMOVE'
#!/bin/sh
# Stop and disable ONLY this viewer. No router networking, firmware or user data.
if [ -x /etc/init.d/jetkvm-flint ]; then
 /etc/init.d/jetkvm-flint stop || exit 1
 /etc/init.d/jetkvm-flint disable || exit 1
fi
REMOVE
cd "$repo"
wrap=("$froot"); if [ "$(uname -s)" = Darwin ]; then fd="$(cd "$(dirname "$froot")/.." && pwd)"; wrap+=(-l "$fd/lib/libfakeroot-0.dylib" -f "$fd/bin/faked"); fi
# Use an empty ID database under fakeroot: package file owners resolve to
# Linux root:root rather than the host computer's user/group.
name="jetkvm-flint_${version}_${arch}.apk"
SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-0}" "${wrap[@]}" "$apk" --root "$stage/ids" mkpkg --files "$stage/root" --xattrs=no --rootnode=no \
 --info "name:jetkvm-flint" --info "version:$version" --info "arch:$arch" \
 --info "license:GPL-2.0-only" --info "origin:jetkvm-flint" --info "description:JetKVM local device console with native UGREEN capture for stock OpenWrt" \
 --info "url:https://github.com/jetkvm/kvm" --script "pre-deinstall:$stage/pre-deinstall" \
 --sign "$keys/jetkvm-local.rsa" --output "$stage/$name"
"$apk" --keys-dir "$stage/keys" verify "$stage/$name"
"$apk" adbdump "$stage/$name" > "$stage/metadata"
python3 - "$stage/metadata" <<'PY'
import re,sys
s=open(sys.argv[1]).read()
assert 'arch: aarch64_cortex-a53' in s and 'name: jetkvm-flint' in s
assert all(x=='root' for x in re.findall(r'^\s+(?:user|group): (\S+)',s,re.M))
assert not re.search(r'^\s+mode: [2467][0-7]{3}',s,re.M)
for bad in ('server.key','password.txt','password.bcrypt','password.sha256','/etc/config/','firmware.bin','.ko'):
 assert bad not in s,bad
PY
mv "$stage/$name" "$pkg/$name"; chmod 644 "$pkg/$name" "$pkg/jetkvm-local.rsa.pub"; (cd "$pkg"; shasum -a 256 "$name" > "$name.sha256"); echo "Signed and verified: $pkg/$name"

