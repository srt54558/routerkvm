#!/bin/bash
# NO ROUTER ACCESS without --apply. Only use after user notice/approval for this
# exact private-LAN application transaction and when all viewer tabs are closed.
set -euo pipefail
cd "$(dirname "$0")/../.."
if [[ ${1:-} != --apply || -z ${2:-} ]];then
 printf '%s\n' 'No changes made. --apply requires the signed APK and an approved maintenance window.' \
 'Writes: local temp staging, one APK/world database entry, app files in /opt/jetkvm-flint, its init/boot links, private prior-app rollback.' \
 'No kernel, firmware, firewall, Wi-Fi, router settings, package feeds or system trust keys changed.'
 exit 0
fi
package="$2";access=../Flint-access;apk="${APK_TOOL:-$PWD/.flint-build/apk/build/src/apk}";hasher="$PWD/.flint-build/bin/flint-hash-mac"
test -x "$apk";test -x "$hasher";test -f "$package";test -f "$access/password.txt";test -r "$access/router-viewer.crt"
keys=$(cd "$(dirname "$package")" && pwd);test -f "$keys/jetkvm-local.rsa.pub"
"$apk" --keys-dir "$keys" verify "$package"; (cd "$keys"; shasum -c "$(basename "$package").sha256")
digest=$(shasum -a 256 "$package" | cut -d' ' -f1)
sshx=(ssh -o BatchMode=yes -o StrictHostKeyChecking=yes router)
# Fail before staging if the known endpoint does not match the saved cert.
curl --noproxy '*' --cacert "$access/router-viewer.crt" -fsS --max-time 4 https://10.20.10.1:9443/device/status >/dev/null
tmp=$("${sshx[@]}" 'umask 077; mktemp -d /tmp/jetkvm-native.XXXXXXXX')
case "$tmp" in /tmp/jetkvm-native.????????);;*)exit 2;;esac
remoteOwns=0
clean(){ [ "$remoteOwns" = 0 ] || return 0; "${sshx[@]}" "rm -f '$tmp/candidate.apk' '$tmp/keys/jetkvm-local.rsa.pub' '$tmp/check-legacy' '$tmp/verifier' '$tmp/expected.crt' '$tmp/apply.sh' '$tmp/ack' '$tmp/started'; rmdir '$tmp/keys' '$tmp' 2>/dev/null || true" >/dev/null || true; }
trap clean EXIT
"${sshx[@]}" "umask 077; mkdir '$tmp/keys';cat >'$tmp/candidate.apk'" < "$package"
"${sshx[@]}" "cat >'$tmp/keys/jetkvm-local.rsa.pub'" < "$keys/jetkvm-local.rsa.pub"
"${sshx[@]}" "cat >'$tmp/expected.crt'" < "$access/router-viewer.crt"
"$hasher" < "$access/password.txt" | "${sshx[@]}" "cat >'$tmp/verifier'"
tr -d '\n' < "$access/password.txt" | shasum -a 256 | cut -d' ' -f1 | "${sshx[@]}" "cat >'$tmp/check-legacy'"
"${sshx[@]}" "cat >'$tmp/apply.sh'" < ports/flint4/migrate-native-remote.sh
"${sshx[@]}" "sh '$tmp/apply.sh' '$tmp' '$digest'" & job=$!; remoteOwns=1
for i in {1..46};do
 if ! kill -0 "$job" 2>/dev/null;then wait "$job";exit $?;fi
 if "${sshx[@]}" "test -f '$tmp/started'" 2>/dev/null && curl --noproxy '*' --cacert "$access/router-viewer.crt" -fsS --max-time 2 https://10.20.10.1:9443/device/status 2>/dev/null | python3 -c 'import json,sys;d=json.load(sys.stdin);sys.exit(0 if d.get("sku")=="gl-be14000" and d.get("isSetup") is True else 1)' 2>/dev/null;then
  "${sshx[@]}" "umask 077; touch '$tmp/ack'";wait "$job";exit $?
 fi
 sleep 1
done
wait "$job"

