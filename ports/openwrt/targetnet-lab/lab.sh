#!/bin/sh
# Run only in the disposable, network-none container created by run.sh.
set -eu
[ -f /.dockerenv ] && [ "$(ip -o link show | wc -l)" -eq 1 ] || { echo 'Container network is not empty' >&2; exit 1; }
mkdir -p /run/netns /run/rklab
cleanup() {
 [ ! -f /run/rklab/d.pid ] || kill "$(cat /run/rklab/d.pid)" 2>/dev/null || true
 for n in 1 2; do ip link del "peer$n" 2>/dev/null || true; done
 for n in 1 2; do ip netns del "rk$n" 2>/dev/null || true; done
 ip link del labbr 2>/dev/null || true
}
trap cleanup EXIT HUP INT TERM
ip link add labbr type bridge
ip addr add 192.0.2.1/24 dev labbr
ip link set labbr up
ip link set lo up
for n in 1 2; do
 ip netns add "rk$n"
 ip link add "peer$n" type veth peer name "slot$n"
 ip link set "peer$n" master labbr
 ip link set "peer$n" up
 ip link set "slot$n" netns "rk$n"
 ip -n "rk$n" link set "slot$n" address "02:52:4b:00:00:0$n"
 ip -n "rk$n" link set "slot$n" up
 ip -n "rk$n" link set lo up
done
dnsmasq --conf-file=/dev/null --interface=labbr --bind-interfaces --port=0 --no-resolv --user=root --group=root --dhcp-authoritative --dhcp-range=192.0.2.10,192.0.2.20,255.255.255.0,5m --dhcp-host=02:52:4b:00:00:01,192.0.2.11 --dhcp-host=02:52:4b:00:00:02,192.0.2.12 --dhcp-leasefile=/run/rklab/leases --pid-file=/run/rklab/d.pid
cat >/run/rklab/hook <<'HOOK'
#!/bin/sh
[ "$1" != bound ] || printf '%s\n' "$ip" >"/run/rklab/$interface.lease"
HOOK
chmod 700 /run/rklab/hook
for n in 1 2; do
 ip netns exec "rk$n" udhcpc -f -q -n -t 3 -T 2 -i "slot$n" -s /run/rklab/hook
 [ "$(cat "/run/rklab/slot$n.lease")" = "192.0.2.1$n" ]
done
cleanup
trap - EXIT HUP INT TERM
[ -z "$(ip netns list)" ]
[ "$(ip -o link show | wc -l)" -eq 1 ]
echo 'PASS: 192.0.2.11 and 192.0.2.12; namespaces and bridge removed.'
