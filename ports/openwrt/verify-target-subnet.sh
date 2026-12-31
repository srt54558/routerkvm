#!/bin/sh
# OFFLINE LAB ONLY. No dependency installation. Never run on the router.
# Requires a disposable Linux container with unprivileged user+network+mount
# namespaces available, iproute2, dnsmasq and BusyBox udhcpc already installed.
set -eu
[ ! -e /etc/openwrt_release ] || { echo "Refusing an OpenWrt host" >&2; exit 77; }
[ -f /.dockerenv ] || [ -f /run/.containerenv ] || { echo "Disposable container required" >&2; exit 77; }
for t in ip udhcpc dnsmasq unshare mount readlink; do command -v "$t" >/dev/null || { echo "missing $t"; exit 77; }; done
if [ "${1:-}" != --inner ]; then
 export RK_PARENT_NET="$(readlink /proc/self/ns/net)"
 exec unshare --user --map-root-user --net --mount --pid --fork --mount-proc --propagation private /bin/sh "$0" --inner
fi
[ "$$" = 1 ] && [ -n "${RK_PARENT_NET:-}" ] && [ "$(readlink /proc/self/ns/net)" != "$RK_PARENT_NET" ] && [ "$(ip -o link show | wc -l)" -eq 1 ] || { echo "Not isolated: aborting"; exit 77; }
mount -t tmpfs -o size=2m tmpfs /run
mkdir -p /run/netns /run/rklab
ip link add labbr type bridge; ip address add 192.0.2.1/24 dev labbr; ip link set labbr up; ip link set lo up
for n in 1 2; do
 ip netns add "rk$n"
 ip link add "peer$n" type veth peer name "slot$n"
 ip link set "peer$n" master labbr; ip link set "peer$n" up
 ip link set "slot$n" netns "rk$n"
 ip -n "rk$n" link set "slot$n" address "02:52:4b:00:00:0$n"
 ip -n "rk$n" link set "slot$n" up; ip -n "rk$n" link set lo up
done
# Fixture leases only; no nameserver, routing, firewall or DHCP config on caller.
dnsmasq --conf-file=/dev/null --interface=labbr --bind-interfaces --port=0 --no-resolv --user=root --group=root --dhcp-authoritative --dhcp-range=192.0.2.10,192.0.2.20,255.255.255.0,5m --dhcp-host=02:52:4b:00:00:01,192.0.2.11 --dhcp-host=02:52:4b:00:00:02,192.0.2.12 --dhcp-leasefile=/run/rklab/leases --pid-file=/run/rklab/d.pid
cat >/run/rklab/hook <<'SH'
#!/bin/sh
if [ "$1" = bound ];then printf '%s\n' "$ip" >"/run/rklab/$interface.lease";fi
SH
chmod 700 /run/rklab/hook
for n in 1 2; do
 ip netns exec "rk$n" udhcpc -f -q -n -t 3 -T 2 -i "slot$n" -s /run/rklab/hook
 [ "$(cat "/run/rklab/slot$n.lease")" = "192.0.2.1$n" ]
done
echo "PASS: two distinct DHCP assignments in disposable L2 lab (not a GL.iNet dashboard verification)."
