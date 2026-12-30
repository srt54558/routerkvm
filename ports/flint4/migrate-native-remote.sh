#!/bin/sh
# Invoked only by the explicit --apply client, after transport/signature and device
# preflight. OpenWrt stays in charge of Wi-Fi, routing, firewall and firmware.
set -eu; umask 077
stage=$1; digest=$2
case "$stage" in /tmp/jetkvm-native.????????) ;; *) exit 2 ;; esac
case "$digest" in *[!0-9a-f]*|'') exit 2;; esac; [ "${#digest}" = 64 ]
base=/opt/jetkvm-flint; init=/etc/init.d/jetkvm-flint
clean_stage(){ rm -f "$stage/candidate.apk" "$stage/check-legacy" "$stage/verifier" "$stage/expected.crt" "$stage/apply.sh" "$stage/ack" "$stage/started" "$stage/keys/jetkvm-local.rsa.pub"; rmdir "$stage/keys" "$stage" 2>/dev/null || true; }
# The remote owns staging after launch, including when the client disconnects.
trap clean_stage EXIT; trap 'exit 1' HUP INT TERM
pkg="$stage/candidate.apk"; keys="$stage/keys"; old=
apkx(){ apk --no-network --repositories-file /dev/null --keys-dir "$keys" "$@"; }
fail(){ echo "Migration halted: $*" >&2; exit 1; }
no_viewers(){ if pidof ugreen-capture >/dev/null 2>&1;then return 1;fi; connections=$(netstat -nt) || return 1; printf '%s\n' "$connections" | awk '$4=="10.20.10.1:9443" && $6=="ESTABLISHED" {occupied=1} END{exit occupied?1:0}'; }
[ "$(id -u)" = 0 ] && [ "$(cat /proc/sys/kernel/hostname)" = GL-BE14000 ] || fail "wrong target"
grep -q "^DISTRIB_ARCH='aarch64_cortex-a53'" /etc/openwrt_release || fail "different package architecture"
ip -4 addr show dev br-lan | grep -q 'inet 10.20.10.1/24 ' || fail "different management subnet"
if apk info -e jetkvm-flint >/dev/null 2>&1; then fail "already package-managed";fi
test ! -L "$base"; test ! -L "$init"; cmp -s "$init" "$base/jetkvm-flint.init" || fail "init script not the pilot"
[ "$(cat "$base/PORT-ID")" = jetkvm-flint4-view-only-v1 ] || fail "unrecognized prior installation"
(cd "$base"; sha256sum -c SHA256SUMS > /dev/null) || fail "local program edits exist"
test ! -L "$base/config";test ! -e "$base/config/userdata";test ! -L "$base/config/userdata"
for f in password.sha256 server.crt server.key;do test -f "$base/config/$f"; test ! -L "$base/config/$f";done
cmp -s "$stage/check-legacy" "$base/config/password.sha256" || fail "Mac credential and pilot do not match"
cmp -s "$stage/expected.crt" "$base/config/server.crt" || fail "certificate has changed"
(cd "$stage"; printf '%s  candidate.apk\n' "$digest" | sha256sum -c -)
apkx verify "$pkg" || fail "invalid package signature"
plan=$(apkx add --no-scripts --simulate "$pkg" 2>&1) || fail "package solver refused candidate"
printf '%s\n' "$plan" | awk '/\) (Installing|Upgrading|Downgrading|Purging|Reinstalling) /{n++;if($0 !~ /\) Installing jetkvm-flint \(/)bad=1} END{exit (n!=1||bad)?1:0}' || fail "unexpected package transaction"
no_viewers || fail "viewer connected; close the browser tab and retry"
sleep 2; no_viewers || fail "viewer connected during preflight"
enabled=0; running=0; if "$init" enabled;then enabled=1;fi; if "$init" status >/dev/null 2>&1;then running=1;else fail "pilot stopped; refusing unintended activation";fi
old=$(mktemp -d /opt/.jetkvm-native-rollback.XXXXXXXX); chmod 700 "$old"
printf '%s %s\n' "$enabled" "$running" > "$old/prior-state"
changed=0
rollback(){
 rc=$?; trap - EXIT HUP INT TERM; set +e
 if [ "$rc" != 0 ] && [ "$changed" = 1 ];then
  echo 'Restoring the previous viewer only.' >&2
  # No package fetch or temp trust path is needed for removal. Never overlay
  # unmanaged pilot files on a path still owned by an installed APK.
  if apk info -e jetkvm-flint >/dev/null 2>&1;then
   [ ! -x "$init" ] || "$init" stop
   if ! apk --no-network --repositories-file /dev/null del --no-scripts jetkvm-flint >/dev/null || apk info -e jetkvm-flint >/dev/null 2>&1;then
    echo "INCOMPLETE rollback: package remains registered. Prior program and private config are intact in $old; no unmanaged files restored. Resolve JetKVM package state first." >&2; clean_stage;exit 125
   fi
  fi
  success=1
  if [ -d "$old/program" ];then
   if [ -e "$base" ];then mv -T "$base" "$old/failed-native" || success=0;fi
   if [ "$success" = 1 ];then mv -T "$old/program" "$base" || success=0;fi
  fi
  if [ -f "$old/init" ] && [ "$success" = 1 ];then mv -fT "$old/init" "$init" || success=0;fi
  if [ -x "$init" ] && [ "$success" = 1 ];then
   cmp -s "$init" "$base/jetkvm-flint.init" || success=0
   (cd "$base" && sha256sum -c SHA256SUMS >/dev/null) || success=0
   if [ "$success" = 1 ];then
    if [ "$enabled" = 1 ];then "$init" enable || success=0;else "$init" disable || success=0;fi
    if [ "$running" = 1 ];then "$init" start || success=0; sleep 1; "$init" status >/dev/null || success=0;fi
   fi
  else success=0;fi
  if [ "$success" = 1 ];then echo 'Prior application, original program manifest and service state restored.' >&2;else echo "INCOMPLETE rollback: examine $old and current application files; no router system settings were changed." >&2;rc=125;fi
 fi
 clean_stage; exit "$rc"
}
trap rollback EXIT; trap 'exit 1' HUP INT TERM
changed=1; "$init" stop
mv -T "$base" "$old/program"; mv -T "$init" "$old/init"
apkx add --no-scripts "$pkg"; apk info -e jetkvm-flint >/dev/null
test -x "$init"; test -x "$base/bin/jetkvm-flint"; test -x "$base/bin/ugreen-capture"
# Keep the old credential/cert and executable together in a protected rollback.
# Expose only the bcrypt verifier, not plaintext or the old SHA, to the new app.
mkdir -m 750 "$base/config"; chown 0:64183 "$base/config"
cp "$old/program/config/server.crt" "$base/config/server.crt"
cp "$old/program/config/server.key" "$base/config/server.key"
cp "$stage/verifier" "$base/config/password.bcrypt"
chown 0:64183 "$base/config/"*;chmod 640 "$base/config/server.key" "$base/config/password.bcrypt";chmod 644 "$base/config/server.crt"
mkdir -m 700 "$base/config/userdata"; chown 64183:64183 "$base/config/userdata"
if [ "$enabled" = 1 ];then "$init" enable;else "$init" disable;fi
if [ "$running" = 1 ];then "$init" start;else fail "pilot was not running; no unattended activation";fi
touch "$stage/started"
# Mac checks the actual private-LAN HTTPS endpoint against its SSH-pinned leaf.
# If SSH drops, authenticated package staging fails or endpoint is unavailable,
# the previous pilot is put back rather than leaving a broken replacement.
for i in $(seq 1 30);do
 if [ -f "$stage/ack" ];then "$init" status >/dev/null; echo "Native package verified. Protected prior installation: $old";changed=0;exit 0;fi
 sleep 1
done
fail "no pinned client-side health acknowledgment"

