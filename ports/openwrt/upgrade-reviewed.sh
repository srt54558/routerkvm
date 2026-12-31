#!/bin/sh
# Local, attended, app-only migration for development packages.
# Never called by the router service or public installer. Caller stages only
# verified files and supplies exact versions/digests after release approval.
set -eu
umask 077
die() { echo "RouterKVM: $*" >&2; exit 1; }
[ "$#" = 7 ] && [ "$(id -u)" = 0 ] || die 'root + stage, old/new versions, old/new APK/ELF digests required'
stage=$1; old=$2; new=$3; oldapk=$4; newapk=$5; oldelf=$6; newelf=$7
case "$stage" in /tmp/routerkvm-upgrade.????????) ;; *) die 'unexpected staging path';; esac
for ver in "$old" "$new"; do printf '%s\n' "$ver" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$' || die 'bad version'; done
for h in "$oldapk" "$newapk" "$oldelf" "$newelf"; do
 [ "${#h}" -eq 64 ] || die 'digest length'; case "$h" in *[!0-9a-f]*) die 'digest must be lowercase hex';; esac
done
init=/etc/init.d/routerkvm; base=/opt/routerkvm; cfg=$base/config
[ ! -L "$base" ] && [ ! -L "$cfg" ] && [ ! -L "$init" ] && [ -d "$cfg" ] || die 'unexpected app layout'
private_dir() {
 [ -d "$1" ] && [ ! -L "$1" ] || return 1
 LC_ALL=C ls -ldn "$1" | awk 'NF>=4 && $1=="drwx------" && $3=="0" && $4=="0"{ok=1} END{exit !ok}'
}
private_dir "$stage" && private_dir "$stage/keys" || die 'not a private staging directory'
for utility in awk grep apk sha256sum cut find sort tar mktemp; do command -v "$utility" >/dev/null || die "missing required tool $utility"; done
for f in old.apk new.apk keys/jetkvm-local.rsa.pub; do [ -f "$stage/$f" ] && [ ! -L "$stage/$f" ] || die 'missing staged material'; done
cd "$stage"
[ ! -e accepted ] && [ ! -L accepted ] || die 'unexpected preexisting health acknowledgement'
hash() { sha256sum "$1" | cut -d' ' -f1; }
[ "$(hash keys/jetkvm-local.rsa.pub)" = 736fa45ee017295125ec858cbda59e5110c60c8f37384e5353cac818517a4340 ] || die 'unexpected signing key'
[ "$(hash old.apk)" = "$oldapk" ] && [ "$(hash new.apk)" = "$newapk" ] || die 'unexpected package'
apkx() { apk --no-network --repositories-file /dev/null --keys-dir "$stage/keys" "$@"; }
one() { printf '%s\n' "$1" | awk -v action="$2" -v src="$3" -v dst="$4" '
 /^\([0-9]+\/[0-9]+\)/ { n++; if ($1!="(1/1)" || $2!=action || $3!="routerkvm" || $4!="("src || $5!="->" || $6!=dst")")bad=1 } END{exit(n==1 && !bad)?0:1}'; }
state() { find "$cfg" -type f -exec sha256sum '{}' ';' | LC_ALL=C sort; }
[ "$(apkx version -t "$old" "$new")" = '<' ] && apkx info -e "routerkvm=$old" >/dev/null || die 'not the expected installed version'
[ "$(hash "$base/bin/routerkvm")" = "$oldelf" ] || die 'old installed binary mismatch'
apkx verify "$stage/old.apk" "$stage/new.apk" || die 'unsigned or damaged package'
plan=$(apkx add --no-scripts --simulate "$stage/new.apk" 2>&1) && one "$plan" Upgrading "$old" "$new" || die 'not a one-app upgrade'
"$init" running >/dev/null || die 'original app not running; no state change'
[ -z "$(find "$cfg" -type l -print)" ] || die 'unexpected config link; ownership review needed'
backup=$(mktemp -d /opt/.routerkvm-app-rollback.XXXXXXXX); chmod 700 "$backup"
cp "$stage/old.apk" "$backup/routerkvm_$old.apk"; cp "$stage/keys/jetkvm-local.rsa.pub" "$backup/"
echo "Private app recovery directory: $backup"
phase=starting
rollback() {
 rc=$?; trap - EXIT HUP INT TERM
 [ "$rc" = 0 ] && exit 0
 "$init" stop >/dev/null 2>&1 || true
 if [ "$phase" = starting ]; then "$init" start || true; exit "$rc"; fi
 if ! state > "$backup/state.on-error" || [ "$(hash "$backup/state.before")" != "$(hash "$backup/state.on-error")" ]; then
   echo 'App state changed; stopped, preserving BOTH states. Never auto-restore old credentials, scopes or second factor.' >&2; exit 125
 fi
 if apkx info -e "routerkvm=$new" >/dev/null; then
   plan=$(apkx add --no-scripts --simulate "$stage/old.apk" 2>&1) && one "$plan" Downgrading "$new" "$old" && apkx add --no-scripts "$stage/old.apk" || { echo 'Rollback refused; retained recovery package' >&2; exit 125; }
 fi
 apkx info -e "routerkvm=$old" >/dev/null && [ "$(hash "$base/bin/routerkvm")" = "$oldelf" ] && "$init" start || { echo 'Original code not verified: app remains stopped' >&2; exit 125; }
 echo 'Previous signed application restored; app data was NOT reverted.' >&2; exit "$rc"
}
trap rollback EXIT; trap 'exit 1' HUP INT TERM
"$init" stop
state > "$backup/state.before"
tar -C "$base" -cf "$backup/config-before.tar" config
phase=installing
apkx add --no-scripts "$stage/new.apk" || die 'package transaction failed'
apkx info -e "routerkvm=$new" >/dev/null && [ "$(hash "$base/bin/routerkvm")" = "$newelf" ] || die 'installed package or binary mismatch'
"$init" start
# Out-of-process Mac check must verify TLS, identity/revision and public/anonymous
# endpoint boundaries. Do not silently roll forward on a half-alive service.
i=0
while [ "$i" -lt 60 ]; do
 if [ -f "$stage/accepted" ] && [ "$(cat "$stage/accepted")" = "$newelf" ]; then
  "$init" running >/dev/null || die 'app not running'; trap - EXIT HUP INT TERM
  echo "RouterKVM $new active. Recovery: $backup"; exit 0
 fi
 sleep 1; i=$((i+1))
done
die 'did not receive pinned health verification within 60 seconds'
