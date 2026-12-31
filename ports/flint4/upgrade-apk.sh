#!/bin/bash
# Upgrade just the already package-managed app; a dry run makes NO SSH calls.
set -euo pipefail
cd "$(dirname "$0")/../.."
if [[ ${1:-} != --apply || $# != 3 ]]; then
 cat <<'HELP'
No changes made. After authorization: upgrade-apk.sh --apply /path/to/routerkvm_0.5.13-r2_aarch64_cortex-a53.apk EXPECTED_SHA256
Stops and restarts only jetkvm-flint. Migrates the signed native APK to routerkvm,
retains app-only configuration and a private rollback. No reboot, kernel,
firmware, router/network settings, persistent signing key or repository edits.
HELP
 exit 0
fi
new="$2"; expected="$3"; [[ $expected =~ ^[0-9a-f]{64}$ ]]
pkgdir=$(cd "$(dirname "$new")" && pwd)
new="$pkgdir/$(basename "$new")"
[[ $(basename "$new") == routerkvm_0.5.13-r2_aarch64_cortex-a53.apk ]]
old="$pkgdir/jetkvm-flint_0.5.13-r1_aarch64_cortex-a53.apk"
oldhash=29b06a69454813436be8de86591eefc7389fbb8e63a262c3a4963b522c364485
apk="${APK_TOOL:-$PWD/.flint-build/apk/build/src/apk}"
crt=../Flint-access/router-viewer.crt
[[ $(shasum -a 256 "$old" | cut -d' ' -f1) == "$oldhash" ]]
[[ $(shasum -a 256 "$new" | cut -d' ' -f1) == "$expected" ]]
"$apk" --keys-dir "$pkgdir" verify "$old" "$new"
addr='https://10.20.10.1:9443'
health(){ curl --noproxy '*' --cacert "$crt" -fsS --max-time 3 "$addr/device/status" | python3 -c 'import json,sys;d=json.load(sys.stdin);sys.exit(not (d.get("sku")=="gl-be14000" and d.get("isSetup") is True))'; }
health
s=(ssh -o BatchMode=yes -o StrictHostKeyChecking=yes router)
stage=$("${s[@]}" 'umask 077; mktemp -d /tmp/jetkvm-update.XXXXXXXX')
[[ $stage =~ ^/tmp/jetkvm-update\.[A-Za-z0-9]{8}$ ]]
owner=0
clean(){ [[ $owner != 0 ]] || "${s[@]}" "rm -f '$stage/new.apk' '$stage/old.apk' '$stage/remote.sh' '$stage/cert' '$stage/keys/jetkvm-local.rsa.pub'; rmdir '$stage/keys' '$stage' 2>/dev/null || true" >/dev/null || true; }
trap clean EXIT
"${s[@]}" "umask 077; mkdir '$stage/keys';cat >'$stage/new.apk'" < "$new"
"${s[@]}" "cat >'$stage/old.apk'" < "$old"
"${s[@]}" "cat >'$stage/keys/jetkvm-local.rsa.pub'" < "$pkgdir/jetkvm-local.rsa.pub"
"${s[@]}" "cat >'$stage/cert'" < "$crt"
"${s[@]}" "cat >'$stage/remote.sh'" < ports/flint4/upgrade-apk-remote.sh
"${s[@]}" "sh '$stage/remote.sh' '$stage' '$expected'" & job=$!; owner=1
for i in {1..100}; do
 if ! kill -0 "$job" 2>/dev/null; then wait "$job";exit $?; fi
 if "${s[@]}" "test -e '$stage/started'" 2>/dev/null && health 2>/dev/null &&
    curl --noproxy '*' --cacert "$crt" -fsS --max-time 3 "$addr/" | grep '<title>RouterKVM</title>' >/dev/null; then
  "${s[@]}" "touch '$stage/ack'";wait "$job";exit $?
 fi
 sleep 1
done
wait "$job"
