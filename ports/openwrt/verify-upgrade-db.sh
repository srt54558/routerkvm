#!/bin/sh
# MAC/LINUX HOST ONLY. Fresh throwaway APK database; no hook execution, router,
# device access, repository changes or system-wide key trust. Tests real signed
# old→new→old single-package transactions and ownership before router deployment.
set -eu
[ "$#" = 5 ] || { echo "usage: verify-upgrade-db.sh apk absolute-old.apk absolute-new.apk absolute-public.pem target-arch" >&2; exit 2; }
[ ! -e /etc/openwrt_release ] || { echo 'off-router tool only' >&2; exit 2; }
apk=$1; old=$2; new=$3; public=$4; arch=$5
for f in "$apk" "$old" "$new" "$public"; do case "$f" in /*) test -f "$f" ;; *) echo "absolute file required" >&2; exit 2;; esac; done
case "$arch" in aarch64_*) ;; *) exit 2;; esac
umask 077; stage=$(mktemp -d "${TMPDIR:-/tmp}/routerkvm-verify.XXXXXXXX"); trap 'rm -rf "$stage"' EXIT
db=$stage/root; keys=$stage/keys; mkdir -p "$db" "$keys"
cp "$public" "$keys/jetkvm-local.rsa.pub"
[ "$(shasum -a 256 "$keys/jetkvm-local.rsa.pub" | cut -d' ' -f1)" = 736fa45ee017295125ec858cbda59e5110c60c8f37384e5353cac818517a4340 ]
ap() { "$apk" --root "$db" --arch "$arch" --no-network --repositories-file /dev/null --keys-dir "$keys" "$@"; }
ap verify "$old" "$new"
ap add --usermode --initdb --no-scripts "$old"
base=$db/opt/routerkvm; o=$(shasum -a 256 "$base/bin/routerkvm" | cut -d' ' -f1)
mkdir -p "$base/config"; printf 'preserve-this-configuration\n' > "$base/config/fixture"
one() { printf '%s\n' "$1" | awk -v action="$2" '/^\([0-9]+\/[0-9]+\)/ {n++; if($1!="(1/1)" || $2!=action || $3!="routerkvm")bad=1} END{exit(n==1&&!bad)?0:1}'; }
plan=$(ap add --simulate --no-scripts "$new" 2>&1); one "$plan" Upgrading
ap add --no-scripts "$new"
n=$(shasum -a 256 "$base/bin/routerkvm" | cut -d' ' -f1); [ "$n" != "$o" ]
plan=$(ap add --simulate --no-scripts "$old" 2>&1); one "$plan" Downgrading
ap add --no-scripts "$old"
[ "$(shasum -a 256 "$base/bin/routerkvm" | cut -d' ' -f1)" = "$o" ]
ap del --no-scripts routerkvm; [ ! -e "$base/bin/routerkvm" ]
[ "$(cat "$base/config/fixture")" = preserve-this-configuration ]
printf 'PASS signed package-only upgrade, downgrade, uninstall and app state retention. Old ELF %s; new ELF %s.\n' "$o" "$n"
