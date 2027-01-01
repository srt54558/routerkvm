#!/bin/ash
# udhcpc runs this inside the slot namespace; never invoke OpenWrt stock hooks.
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077
WORK=/var/run/routerkvm/targets/.work
INGRESS=/opt/routerkvm/bin/rk-target-ingress
slot=${RK_TARGET_SLOT-} dev=${RK_TARGET_IF-} prefix=${RK_TARGET_PREFIX-}
case "$slot" in ''|[!a-z]*|*[!a-z0-9-]*) exit 1;; esac
[ "${#slot}" -le 32 ] || exit 1
case "$dev" in ''|*[!a-zA-Z0-9_.-]*) exit 1;; esac
[ "${#dev}" -le 15 ] && [ "${interface-}" = "$dev" ] || exit 1
case "$prefix" in ''|*[!0-9]*) exit 1;; esac
[ "$prefix" -le 30 ] || exit 1
[ ! -L "$WORK" ] && [ -d "$WORK" ] && [ "$(ls -ldn "$WORK" | awk '{print $3 ":" $4 ":" $1}')" = 0:0:drwx------ ] || exit 1
file=$WORK/$slot.ip
case "$1" in
    deconfig|nak)
        rm -f "$file" "/var/run/routerkvm/targets/$slot.address-state" || exit 1
        ip -4 addr flush dev "$dev" scope global || exit 1
        ;;
    bound|renew)
        address=${ip-}
        # validate supplies the authoritative per-slot subnet and excludes the
        # management address, network and broadcast addresses.
        if ! "$INGRESS" validate "$slot" "$address"; then
            rm -f "$file"
            ip -4 addr flush dev "$dev" scope global
            exit 1
        fi
        previous=$(cat "$file" 2>/dev/null)
        [ "$previous" = "$address" ] && exit 0
        rm -f "$file" || exit 1
        ip -4 addr flush dev "$dev" scope global || exit 1
        # New static assignments must not claim an already occupied address.
        # r9 root-owned static assignments are preserved on migration; all
        # subsequently app-selected static IPs need a real duplicate check.
        if [ "${RK_TARGET_ADDRESS-dhcp}" != dhcp ] && ! "$INGRESS" inherited-static "$slot" "$address"; then
            command -v arping >/dev/null 2>&1 || exit 1
            arping -D -q -I "$dev" -c 3 -w 4 "$address" || exit 1
        fi
        ip addr add "$address/$prefix" dev "$dev" || exit 1
        tmp=$WORK/.$slot.ip.$$
        trap 'rm -f "$tmp"' EXIT HUP INT TERM
        printf '%s\n' "$address" > "$tmp" && mv -f "$tmp" "$file" || exit 1
        # Move from the private work directory into the sticky published
        # directory, never write through an attacker-selected filename.
        printf '%s %s\n' "${RK_TARGET_ADDRESS-dhcp}" "$address" > "$tmp" && chmod 0644 "$tmp" && mv -f "$tmp" "/var/run/routerkvm/targets/$slot.address-state" || exit 1
        ;;
esac
