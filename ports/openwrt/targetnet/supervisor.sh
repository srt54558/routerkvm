#!/bin/ash
# Foreground procd service. All mutable networking belongs to recorded slots.
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077
BASE=/var/run/routerkvm
TARGETS=$BASE/targets
WORK=$TARGETS/.work
INGRESS=/opt/routerkvm/bin/rk-target-ingress
HOOK=/opt/routerkvm/bin/rk-target-net-lease-hook
LOCK=$WORK/supervisor.lock

log() { echo "rk-target-supervisor: $*" >&2; }
# Never follow a final-component symlink or adopt a directory with unsafe metadata.
dir() {
    path=$1 owner=$2 mode=$3
    if [ ! -e "$path" ] && [ ! -L "$path" ]; then
        mkdir -m "$mode" "$path" || return 1
        chown "$owner" "$path" || return 1
        chmod "$mode" "$path" || return 1
    fi
    [ ! -L "$path" ] && [ -d "$path" ] &&
        [ "$(ls -ldn "$path" | awk '{print $3 ":" $4 ":" $1}')" = "$owner:$(case "$mode" in 755) echo drwxr-xr-x;; 1770) echo drwxrwx--T;; 700) echo drwx------;; esac)" ]
}
valid_name() { case "$1" in ''|*[!a-zA-Z0-9_.-]*) return 1;; esac; [ "${#1}" -le 15 ]; }
valid_slot() { case "$1" in ''|[!a-z]*|*[!a-z0-9-]*) return 1;; esac; [ "${#1}" -le 32 ]; }
number() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
ns_inode() { ls -Lid "/var/run/netns/$1" 2>/dev/null | awk '{print $1}'; }
if_index() { cat "/sys/class/net/$1/ifindex" 2>/dev/null; }

# State files are root-private. Compare kernel identities before touching objects:
# a same-named interface or namespace created by somebody else is never removed.
cleanup_one() {
    state=$1
    [ -f "$state" ] && [ ! -L "$state" ] || return 1
    read -r slot ns inode host index dhcp proxy extra < "$state" || return 1
    valid_slot "$slot" && valid_name "$ns" && valid_name "$host" && number "$inode" || return 1
    [ "$index" = - ] || number "$index" || return 1
    [ "$dhcp" = - ] || number "$dhcp" || return 1
    [ "$proxy" = - ] || number "$proxy" || return 1
    [ -z "$extra" ] || return 1
    current=$(ns_inode "$ns")
    if [ "$current" = "$inode" ]; then
        for pid in "$dhcp" "$proxy"; do
            [ "$pid" = - ] && continue
            # A PID may have been reused. Only signal a process still in our netns.
            [ "$(ls -Lid "/proc/$pid/ns/net" 2>/dev/null | awk '{print $1}')" = "$inode" ] && kill "$pid" 2>/dev/null || :
        done
        for pid in "$dhcp" "$proxy"; do
            [ "$pid" = - ] || wait "$pid" 2>/dev/null || :
        done
    elif [ -n "$current" ]; then
        log "namespace $ns no longer matches its record; refusing cleanup"
        return 1
    fi
    if [ "$index" != - ]; then
        actual=$(if_index "$host")
        if [ "$actual" = "$index" ]; then
            ip link delete dev "$host" || return 1
        elif [ -n "$actual" ]; then
            log "interface $host no longer matches its record; refusing cleanup"
            return 1
        fi
    fi
    [ -z "$current" ] || ip netns delete "$ns" || return 1
    rm -f "$WORK/$slot.ip" "$state"
}
cleanup_all() {
    failed=0
    for state in "$WORK"/slots/*.state; do
        [ -e "$state" ] || continue
        cleanup_one "$state" || failed=1
    done
    return "$failed"
}
finish() {
    trap '' TERM INT HUP
    cleanup_all || log 'some recorded resources could not be safely cleaned up'
    rm -f "$WORK/plan.$$"
    rm -f "$LOCK/pid"
    rmdir "$LOCK" 2>/dev/null || :
}
write_state() {
    printf '%s %s %s %s %s %s %s\n' "$slot" "$ns" "$inode" "$host" "$index" "$dhcp" "$proxy" > "$WORK/slots/$slot.tmp" &&
        mv -f "$WORK/slots/$slot.tmp" "$WORK/slots/$slot.state"
}

# /var/run is a conventional system symlink on OpenWrt; do not adopt links below it.
if [ ! -e "$BASE" ] && [ ! -L "$BASE" ]; then
    dir "$BASE" 0:0 755 || exit 1
fi
[ ! -L "$BASE" ] && [ -d "$BASE" ] || exit 1
# The USB broker changes this shared parent to root:64183 0750.
case "$(ls -ldn "$BASE" | awk '{print $3 ":" $4 ":" $1}')" in 0:0:drwxr-xr-x|0:64183:drwxr-x---) :;; *) log 'unsafe runtime parent'; exit 1;; esac
dir "$TARGETS" 0:64183 1770 && dir "$WORK" 0:0 700 && dir "$WORK/slots" 0:0 700 || { log 'unsafe runtime directory'; exit 1; }
if ! mkdir "$LOCK" 2>/dev/null; then
    [ ! -L "$LOCK" ] && [ -d "$LOCK" ] && [ "$(ls -ldn "$LOCK" | awk '{print $3 ":" $4 ":" $1}')" = 0:0:drwx------ ] || exit 1
    old=$(cat "$LOCK/pid" 2>/dev/null)
    number "$old" || { log 'invalid supervisor lock'; exit 1; }
    if kill -0 "$old" 2>/dev/null; then log 'supervisor already running'; exit 1; fi
    rm -f "$LOCK/pid" && rmdir "$LOCK" && mkdir "$LOCK" || exit 1
fi
printf '%s\n' "$$" > "$LOCK/pid" || exit 1
trap 'exit 0' TERM INT HUP
trap finish EXIT
cleanup_all || exit 1
"$INGRESS" plan > "$WORK/plan.$$" || { log 'cannot load target plan'; exit 1; }
exec 3< "$WORK/plan.$$"
read -r tag enabled bridge subnet cidr mgmt port extra <&3 || exit 1
[ "$tag" = config ] || exit 1
if [ "$enabled" = disabled ]; then
    [ -z "$bridge$subnet$cidr$mgmt$port$extra" ] || exit 1
    exit 0
fi
[ "$enabled" = enabled ] && valid_name "$bridge" && [ "$port" = 443 ] && [ -z "$extra" ] || exit 1
prefix=${cidr#*/}
number "$prefix" && [ "$prefix" -le 30 ] || exit 1
[ -d "/sys/class/net/$bridge/bridge" ] || { log 'management interface is not a bridge'; exit 1; }
while read -r tag slot mac host ns hostmac hostname staticip extra <&3; do
    [ "$tag" = slot ] && valid_slot "$slot" && valid_name "$host" && valid_name "$ns" && [ "$hostname" = "$slot-kvm" ] && [ -n "$staticip" ] && [ -z "$extra" ] || exit 1
    # ip netns add and link add must both fail rather than reuse an existing object.
    [ ! -e "/var/run/netns/$ns" ] && [ ! -L "/var/run/netns/$ns" ] && [ ! -e "/sys/class/net/$host" ] || { log "slot $slot conflicts with an existing resource"; exit 1; }
    ip netns add "$ns" || exit 1
    inode=$(ns_inode "$ns")
    number "$inode" || { log "cannot identify namespace $ns"; exit 1; }
    index=- dhcp=- proxy=-
    write_state || exit 1
    ip link add "$host" type veth peer name "$ns" || exit 1
    index=$(if_index "$host")
    number "$index" && write_state || exit 1
    ip link set dev "$host" address "$hostmac" || exit 1
    ip link set dev "$ns" address "$mac" || exit 1
    ip link set dev "$ns" netns "$ns" || exit 1
    ip link set dev "$host" master "$bridge" || exit 1
    ip link set dev "$host" up || exit 1
    ip -n "$ns" link set dev lo up || exit 1
    ip -n "$ns" link set dev "$ns" up || exit 1
    if [ "$staticip" = - ]; then
        RK_TARGET_SLOT=$slot RK_TARGET_IF=$ns RK_TARGET_PREFIX=$prefix ip netns exec "$ns" udhcpc -f -B -i "$ns" -x "hostname:$hostname" -s "$HOOK" &
        dhcp=$!
    else
        RK_TARGET_SLOT=$slot RK_TARGET_IF=$ns RK_TARGET_PREFIX=$prefix interface=$ns ip=$staticip ip netns exec "$ns" "$HOOK" bound || exit 1
    fi
    write_state || exit 1
    ip netns exec "$ns" "$INGRESS" serve "$slot" &
    proxy=$!
    write_state || exit 1
done
exec 3<&-
# A child exiting is a service failure; procd can restart the complete lifecycle.
while :; do
    for state in "$WORK"/slots/*.state; do
        [ -e "$state" ] || continue
        read -r s n i h x d p < "$state" || exit 1
        { [ "$d" = - ] || kill -0 "$d" 2>/dev/null; } && kill -0 "$p" 2>/dev/null || { log "slot $s process exited"; exit 1; }
    done
    sleep 2 & wait $!
done
