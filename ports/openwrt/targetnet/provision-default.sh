#!/bin/sh
# Called only after new-install bootstrap. Read-only capability checks; never
# create a network object here. Arguments permit isolated fixture testing.
set -eu
config=$1 sys=$2 kernel_config=$3
file=$config/target-net.json
[ ! -e "$file" ] && [ ! -L "$file" ] || exit 0
for cmd in ip udhcpc jsonfilter gzip; do command -v "$cmd" >/dev/null 2>&1 || exit 0; done
[ -x /opt/routerkvm/bin/rk-target-ingress ] || exit 0
ip netns list >/dev/null 2>&1 || exit 0
[ -r "$kernel_config" ] || exit 0
kernel=$(gzip -cd "$kernel_config" 2>/dev/null) || exit 0
printf '%s\n' "$kernel" | grep -qx 'CONFIG_NET_NS=y' || exit 0
if [ ! -d "$sys/module/veth" ]; then
 printf '%s\n' "$kernel" | grep -qx 'CONFIG_VETH=y' || exit 0
fi
bridge=$(jsonfilter -i "$config/platform.json" -e '@.managementInterface' 2>/dev/null) || exit 0
case "$bridge" in ''|*[!a-zA-Z0-9_.-]*) exit 0;; esac
[ "${#bridge}" -le 15 ] && [ -d "$sys/class/net/$bridge/bridge" ] || exit 0
# NET_ADDR_SET (3) means the bridge MAC was explicitly assigned.
[ "$(cat "$sys/class/net/$bridge/addr_assign_type" 2>/dev/null)" = 3 ] || exit 0
[ -r "$sys/class/net/$bridge/address" ] || exit 0
mac=$(cat "$sys/class/net/$bridge/address")
case "$mac" in 00:00:00:00:00:00|'') exit 0;; esac
# noclobber protects a concurrently supplied preference, including symlinks.
umask 077
(set -C; printf '%s\n' '{"enabled":true,"slots":["default"],"ports":[443]}' > "$file") 2>/dev/null || exit 0
if ! chown 0:64183 "$file" || ! chmod 0640 "$file"; then
 rm -f "$file"
 exit 0
fi
