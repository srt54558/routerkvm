#!/bin/sh
set -eu
[ -f /.dockerenv ] && [ "$(ip -o link show | wc -l)" -eq 1 ] || exit 1
chmod 755 /opt/routerkvm/bin/*
ip link add br-lan type bridge
ip link set br-lan address 02:52:4b:00:00:01
ip addr add 192.168.77.1/24 dev br-lan
ip link set br-lan up
ip link set lo up
/opt/routerkvm/bin/routerkvm bootstrap
/opt/routerkvm/bin/routerkvm provision-new-auth
# Fixture identity is deliberately provisioned, with onboarding complete.
sed -i 's/"onboarding": *true/"onboarding":false/' /opt/routerkvm/config/userdata/identity.json
chown 64183:64183 /opt/routerkvm/config/userdata/identity.json
chmod 600 /opt/routerkvm/config/userdata/identity.json
mkdir -p /var/run/routerkvm/targets/.work
chown 0:64183 /var/run/routerkvm/targets
chmod 1770 /var/run/routerkvm/targets
chmod 700 /var/run/routerkvm/targets/.work
printf '%s\n' '{"enabled":true,"slots":["default"],"ports":[443],"static_ips":{"default":"192.168.77.14"}}' > /opt/routerkvm/config/target-net.json
chown 0:64183 /opt/routerkvm/config/target-net.json
chmod 640 /opt/routerkvm/config/target-net.json
vMAC=$(/opt/routerkvm/bin/rk-target-ingress plan | awk '$1=="slot" && $2=="default" {print $3}')
[ -n "$vMAC" ] || exit 1
dnsmasq --conf-file=/dev/null --interface=br-lan --bind-interfaces --port=0 --no-resolv --user=root --group=root --dhcp-authoritative --dhcp-host="$vMAC,192.168.77.33" --dhcp-range=192.168.77.30,192.168.77.45,255.255.255.0,5m --dhcp-leasefile=/tmp/leases --pid-file=/tmp/dnsmasq.pid
/opt/routerkvm/bin/routerkvm launch >/tmp/viewer.log 2>&1 & viewer=$!
/opt/routerkvm/bin/rk-target-supervisor >/tmp/supervisor.log 2>&1 & supervisor=$!
trap 'kill "$supervisor" "$viewer" 2>/dev/null || true' EXIT
sleep 10
printf '%s\n' '--- viewer ---'
cat /tmp/viewer.log
printf '%s\n' '--- supervisor ---'
cat /tmp/supervisor.log
printf '%s\n' '--- leases ---'
cat /tmp/leases 2>/dev/null || true
ip -br link
ip netns list
ps -ef
kill -0 "$viewer"
kill -0 "$supervisor"
ip netns add client
ip link add labclient type veth peer name client0
ip link set labclient master br-lan
ip link set labclient up
ip link set client0 netns client
ip -n client addr add 192.168.77.2/24 dev client0
ip -n client link set client0 up
ip -n client link set lo up
hostif=$(ip -o link show | awk -F': ' '$2 ~ /^rk/ {sub(/@.*/, "", $2); print $2; exit}')
[ -n "$hostif" ]
lease=$(cat /var/run/routerkvm/targets/default.lease)
[ "$lease" = 192.168.77.14 ]
[ -n "$lease" ]
password=$(cat /opt/routerkvm/config/first-login.txt)
request() { ip netns exec client curl --noproxy '*' -ksS --max-time 4 "$@"; }
mgmt=https://192.168.77.1:9443
target=https://$lease
code=$(request -o /tmp/login-body -w '%{http_code}' -c /tmp/mgmt.cookie -H "Origin: $mgmt" -H 'Content-Type: application/json' --data "{\"password\":\"$password\"}" "$mgmt/auth/login-local")
[ "$code" = 200 ] || { echo "FAIL management login HTTP $code"; cat /tmp/login-body; exit 1; }
request -b /tmp/mgmt.cookie "$mgmt/routerkvm/consoles" >/tmp/directory
 grep -q "\"ip\":\"$lease\"" /tmp/directory || { echo 'FAIL authenticated directory'; head -c 100 /tmp/directory; echo; exit 1; }
echo 'PASS authenticated management directory'
code=$(request -o /dev/null -w '%{http_code}' "$mgmt/flint/status")
[ "$code" = 403 ] || { echo "FAIL healthy directory mode status HTTP $code (expected 403)"; exit 1; }
request -b /tmp/mgmt.cookie "$mgmt/routerkvm/target-cert/default.crt" >/tmp/target.crt
openssl x509 -in /tmp/target.crt -noout -ext subjectAltName | grep -q "IP Address:$lease" || { echo 'FAIL target certificate IP SAN'; exit 1; }
ip netns exec client openssl s_client -connect "$lease:443" -showcerts </dev/null 2>/dev/null | openssl x509 -out /tmp/served.crt
[ "$(openssl x509 -in /tmp/target.crt -noout -fingerprint -sha256)" = "$(openssl x509 -in /tmp/served.crt -noout -fingerprint -sha256)" ] || { echo 'FAIL served certificate differs from directory'; exit 1; }
echo 'PASS target certificate IP SAN and served fingerprint'
code=$(request -o /dev/null -w '%{http_code}' "$target/flint/video.mjpeg")
[ "$code" != 200 ] || { echo 'FAIL unauthenticated video'; exit 1; }
code=$(request -o /tmp/tlogin -w '%{http_code}' -c /tmp/target.cookie -H "Origin: $target" -H 'Content-Type: application/json' --data "{\"password\":\"$password\"}" "$target/auth/login-local")
[ "$code" = 200 ] || { echo "FAIL target login HTTP $code"; cat /tmp/tlogin; exit 1; }
code=$(request -o /tmp/status -w '%{http_code}' -b /tmp/target.cookie "$target/flint/status")
[ "$code" = 200 ] || { echo "FAIL target status HTTP $code"; cat /tmp/status; exit 1; }
code=$(request -o /dev/null -w '%{http_code}' -b /tmp/target.cookie "$target/flint/status?slot=another")
[ "$code" = 403 ] || { echo "FAIL cross-slot HTTP $code"; exit 1; }
echo 'PASS target login/status and isolation'
# Attended settings via the owner manager; never accept an address solely
# because it was proposed. Poll the matching confirmed root lease and ingress.
login_mgr(){ request -sf -c /tmp/mgmt.cookie -H "Origin: $mgmt" -H 'Content-Type: application/json' --data "{\"password\":\"$password\"}" "$mgmt/auth/login-local" >/dev/null; }
login_mgr
network(){ request -sf -b /tmp/mgmt.cookie "$mgmt/routerkvm/network?slot=$1"; }
post(){ slot=$1; body=$2; request -sf -b /tmp/mgmt.cookie -H "Origin: $mgmt" -H 'Content-Type: application/json' --data "$body" "$mgmt/routerkvm/network?slot=$slot"; }
waitlease(){ how=0; while [ "$(cat "/var/run/routerkvm/targets/$1.lease" 2>/dev/null)" != "$2" ] || ! network "$1" | grep -q '"ready":true'; do how=$((how+1));[ "$how" -lt 100 ] || { cat /tmp/supervisor.log;network "$1";return 1; }; sleep 1;done; }
mgr_target(){ request -sf -b /tmp/mgmt.cookie -H "Origin: $mgmt" -H 'Content-Type: application/json' --data "$1" "$mgmt/routerkvm/targets"; }
# Keep another dedicated target running during a change to the default slot.
mgr_target '{"version":1,"revision":1,"profiles":[{"id":"default","name":"PVE Lab","monitors":[]},{"id":"bench","name":"Spare Bench","monitors":[]}]}' >/tmp/registry
count=0;while [ ! -s /var/run/routerkvm/targets/bench.lease ]; do count=$((count+1));[ "$count" -lt 45 ] || { cat /tmp/supervisor.log;exit 1; };sleep 1; done
bench=$(cat /var/run/routerkvm/targets/bench.lease)
grep -E " $bench spare-bench " /tmp/leases
bench_before=$(cat /var/run/routerkvm/targets/.work/slots/bench.state)
waitlease default 192.168.77.14
post default '{"mode":"dhcp","staticIP":"","expectedMode":"static","expectedStaticIP":"192.168.77.14"}' | grep -q '"pending":true'
waitlease default 192.168.77.33
grep -iE " $vMAC 192.168.77.33 pve-lab " /tmp/leases
post default '{"action":"confirm","expectedMode":"dhcp","expectedStaticIP":""}' | grep -q '"pending":false'
request -sf -b /tmp/mgmt.cookie "$mgmt/routerkvm/target-cert/default.crt" >/tmp/reserved.crt
openssl x509 -in /tmp/reserved.crt -noout -ext subjectAltName | grep -q 'IP Address:192.168.77.33'
echo 'PASS legacy static retained; new permanent slot DHCP; stable MAC reservation, hostname, renewed certificate'
mgr_target '{"version":1,"revision":2,"profiles":[{"id":"default","name":"PVE Office","monitors":[]},{"id":"bench","name":"Spare Bench","monitors":[]}]}' >/tmp/registry
count=0;until grep -iqE " $vMAC 192.168.77.33 pve-office " /tmp/leases;do count=$((count+1));[ "$count" -lt 40 ] || { cat /tmp/supervisor.log;exit 1; };sleep 1;done
waitlease default 192.168.77.33
[ "$(cat /var/run/routerkvm/targets/.work/slots/bench.state)" = "$bench_before" ]
echo 'PASS DHCP rename refreshed hostname without changing stable MAC, reservation or unrelated slot'
# A static candidate must really answer on its new address before confirmation.
post default '{"mode":"static","staticIP":"192.168.77.66","expectedMode":"dhcp","expectedStaticIP":""}' | grep -q '"pending":true'
waitlease default 192.168.77.66
request -sf "https://192.168.77.66/device/status" >/dev/null
# Do not confirm: the supervisor must revert even if the viewer never calls again.
sleep 126
waitlease default 192.168.77.33
network default | grep -q '"pending":false'
request -sf -b /tmp/mgmt.cookie "$mgmt/routerkvm/target-cert/default.crt" >/tmp/rolled.crt
cmp /tmp/rolled.crt /tmp/reserved.crt
echo 'PASS unconfirmed reachable static candidate timed out; original DHCP address and certificate restored'
# Our control client occupies .2. DAD must see its ARP reply and must not
# publish a candidate lease. Keep the manager and the second console alive.
post default '{"mode":"static","staticIP":"192.168.77.2","expectedMode":"dhcp","expectedStaticIP":""}' | grep -q '"pending":true'
n=0;until grep -q 'requested static address is already in use' /tmp/supervisor.log;do n=$((n+1));[ "$n" -lt 35 ] || { cat /tmp/supervisor.log; exit 1; };sleep 1;done
[ "$(cat /var/run/routerkvm/targets/default.lease 2>/dev/null || true)" != 192.168.77.2 ]
post default '{"action":"revert","expectedMode":"static","expectedStaticIP":"192.168.77.2"}' | grep -q '"pending":false'
waitlease default 192.168.77.33
[ "$(cat /var/run/routerkvm/targets/.work/slots/bench.state)" = "$bench_before" ]
echo 'PASS conflict denied on wire, owner reverted via manager, unrelated console kept original namespace and processes'
kill "$supervisor"
wait "$supervisor" || true
code=$(request -b /tmp/mgmt.cookie -o /dev/null -w '%{http_code}' "$mgmt/flint/status")
[ "$code" = 403 ] || { echo "FAIL management recovery HTTP $code (expected 403)"; exit 1; }
request -sf -b /tmp/mgmt.cookie "$mgmt/routerkvm/consoles" > /tmp/recovery
grep -q '"slot":"default"' /tmp/recovery && grep -q '"slot":"bench"' /tmp/recovery && ! grep -Eq '"ip":"[0-9]' /tmp/recovery || { echo 'FAIL pending-only recovery directory'; cat /tmp/recovery;exit 1; }
code=$(request -b /tmp/mgmt.cookie -o /dev/null -w '%{http_code}' "$mgmt/flint/video.mjpeg")
[ "$code" = 403 ] || { echo "FAIL authenticated combined media unexpectedly available: $code"; exit 1; }
echo 'PASS authenticated recovery directory lists both unavailable targets without a media fallback'
ip netns del client
ip link del labclient 2>/dev/null || true
[ -z "$(ip netns list)" ] || { echo 'FAIL leftover target namespace'; ip netns list; exit 1; }
if ip link show "$hostif" >/dev/null 2>&1; then echo 'FAIL leftover target veth'; exit 1; fi
echo 'PASS management recovery and target cleanup'
