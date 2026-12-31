#!/bin/sh
# Only provisioned through upgrade-apk.sh --apply. All package operations run
# without scripts or repositories, and validate against a transient signing key.
set -eu;umask 077
stage=$1; digest=$2
case "$stage" in /tmp/jetkvm-update.????????) ;; *)exit 2;; esac
case "$digest" in *[!0-9a-f]*|'')exit 2;; esac
[ "${#digest}" = 64 ] || exit 2
oldsha=29b06a69454813436be8de86591eefc7389fbb8e63a262c3a4963b522c364485
oldelf=7233023d98a4023687cc46dbff675e811616e7868c42ad477d7f88eb710c8789
base=/opt/jetkvm-flint;cfg=$base/config;init=/etc/init.d/jetkvm-flint
fail(){ echo "JetKVM update halted: $*" >&2;exit 1; }
clean(){ rm -f "$stage/new.apk" "$stage/old.apk" "$stage/remote.sh" "$stage/cert" "$stage/keys/jetkvm-local.rsa.pub" "$stage/ack" "$stage/started";rmdir "$stage/keys" "$stage" 2>/dev/null || true; }
trap clean EXIT;trap 'exit 1' HUP INT TERM
apkx(){ apk --no-network --repositories-file /dev/null --keys-dir "$stage/keys" "$@"; }
one(){ printf '%s\n' "$1" | awk -v action="$2" -v name="$3" '/\) (Installing|Upgrading|Downgrading|Purging|Reinstalling) /{n++;if (index($0,") " action " " name " (")==0)bad=1} END{exit (n!=1||bad)?1:0}'; }
[ "$(id -u)" = 0 ] && [ "$(cat /proc/sys/kernel/hostname)" = GL-BE14000 ] || fail "wrong target"
grep -q "^DISTRIB_ARCH='aarch64_cortex-a53'" /etc/openwrt_release || fail "wrong APK architecture"
[ -d "$cfg/userdata" ] && [ ! -L "$cfg/userdata" ] && [ ! -L "$base" ] && [ ! -L "$cfg" ] && [ ! -L "$init" ] || fail "unexpected installation layout"
cmp -s "$stage/cert" "$cfg/server.crt" || fail "current TLS certificate differs; no automatic key/credential changes"
(cd "$stage"; printf '%s  old.apk\n%s  new.apk\n' "$oldsha" "$digest" | sha256sum -c -)
printf '%s  %s\n' "$oldelf" "$base/bin/jetkvm-flint" | sha256sum -c - || fail "prior executable not the qualified release"
apkx info -e 'jetkvm-flint=0.5.13-r1' >/dev/null || fail "prior APK not 0.5.13-r1"
apkx verify "$stage/old.apk" "$stage/new.apk"
plan=$(apkx add --simulate --no-scripts "$stage/new.apk" 2>&1) || fail "solver refused update"
one "$plan" Installing routerkvm || fail "expected exactly one new package"
new=/opt/routerkvm; service=/etc/init.d/routerkvm
[ ! -e "$new" ] && [ ! -L "$new" ] && [ ! -e "$service" ] && [ ! -L "$service" ] || fail "RouterKVM already exists"
ip -4 addr show dev br-lan | grep -q 'inet 10.20.10.1/24 ' || fail "management LAN changed"
"$init" status >/dev/null || fail "existing service not running"
enabled=0; if "$init" enabled; then enabled=1;fi
idle(){
 if pidof ugreen-capture >/dev/null;then return 1;fi
 connections=$(netstat -nt) || return 1
 printf '%s\n' "$connections" | awk '$4=="10.20.10.1:9443" && $6=="ESTABLISHED" {occupied=1} END{exit occupied?1:0}'
}
idle || fail "existing viewer active"
saved=$(mktemp -d /opt/.routerkvm-rollback.XXXXXXXX); chmod 700 "$saved"
echo "Private rollback directory: $saved"
cp "$stage/old.apk" "$saved/old.apk"
cp "$stage/keys/jetkvm-local.rsa.pub" "$saved/jetkvm-local.rsa.pub"
quiesced=0
rollback(){
 rc=$?;trap - EXIT HUP INT TERM;set +e
 if [ "$rc" != 0 ];then
  echo "RouterKVM migration failed, restoring previous app." >&2
  if [ -x "$service" ];then "$service" stop >/dev/null 2>&1 || true; "$service" disable >/dev/null 2>&1 || true;fi
  if [ -f "$saved/before-start.sha256" ]; then
   if ! (cd "$new/config" && find . -type f -exec sha256sum {} \; | sort) >"$saved/after-stop.sha256" || ! cmp -s "$saved/before-start.sha256" "$saved/after-stop.sha256";then
    echo "Automatic rollback paused. App state changed during health check. Preserving both configurations without reviving old credentials." >&2
    clean;exit 125
   fi
  fi
  if apkx info -e routerkvm >/dev/null;then
   plan=$(apkx del --simulate --no-scripts routerkvm 2>&1) && one "$plan" Purging routerkvm && apkx del --no-scripts routerkvm || rc=125
  fi
  if [ -d "$new/config" ];then mv "$new/config" "$saved/failed-config" || rc=125;fi
  rmdir "$new" 2>/dev/null || true
  if [ "$quiesced" = 1 ];then
   if ! apkx info -e jetkvm-flint >/dev/null;then
    plan=$(apkx add --simulate --no-scripts "$stage/old.apk" 2>&1) && one "$plan" Installing jetkvm-flint && apkx add --no-scripts "$stage/old.apk" || rc=125
   fi
   if [ ! -d "$cfg" ];then cp -a "$saved/config" "$cfg" || rc=125;fi
   if [ "$enabled" = 1 ];then "$init" enable || rc=125;fi
   "$init" start && sleep 1 && "$init" status >/dev/null || rc=125
  fi
  if [ "$rc" = 125 ];then echo "Recovery needs attention. Prior APK and data retained at $saved" >&2;else echo "Original app retained and running.";fi
 fi
 clean;exit "$rc"
}
trap rollback EXIT;trap 'exit 1' HUP INT TERM
# Stage a separate package so that the live service can keep serving until handover.
apkx add --no-scripts "$stage/new.apk"
apkx info -e 'routerkvm=0.5.13-r2' >/dev/null || fail "wrong release registered"
plan=$(apkx del --simulate --no-scripts jetkvm-flint 2>&1) || fail "cannot retire prior package"
one "$plan" Purging jetkvm-flint || fail "solver would change other packages"
idle || fail "a viewer connected during staging"
quiesced=1; "$init" stop
if [ "$enabled" = 1 ];then "$init" disable;fi
cp -a "$cfg" "$saved/config"
cp -a "$saved/config" "$new/config"
cp "$new/platform.example.json" "$new/config/platform.json"
chown 0:0 "$new/config/platform.json"; chmod 644 "$new/config/platform.json"
"$new/bin/routerkvm" provision-auth
(cd "$new/config" && find . -type f -exec sha256sum {} \; | sort) >"$saved/before-start.sha256"
if [ "$enabled" = 1 ];then "$service" enable;fi
"$service" start
touch "$stage/started"
for i in $(seq 1 45);do
 if [ -f "$stage/ack" ];then
  "$service" status >/dev/null
  apkx del --no-scripts jetkvm-flint
  trap clean EXIT;trap 'exit 1' HUP INT TERM
  if [ -d "$cfg" ];then mv "$cfg" "$saved/legacy-config";fi
  rmdir "$base" 2>/dev/null || true
  echo "RouterKVM installed. Private rollback: $saved"
  exit 0
 fi
 sleep 1
done
fail "no certificate-pinned client acknowledgement"
