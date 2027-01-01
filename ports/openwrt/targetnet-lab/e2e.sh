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
printf '%s\n' '{"enabled":true,"slots":["default"],"ports":[443]}' > /opt/routerkvm/config/target-net.json
chown 0:64183 /opt/routerkvm/config/target-net.json
chmod 640 /opt/routerkvm/config/target-net.json
dnsmasq --conf-file=/dev/null --interface=br-lan --bind-interfaces --port=0 --no-resolv --user=root --group=root --dhcp-authoritative --dhcp-range=192.168.77.10,192.168.77.20,255.255.255.0,5m --dhcp-leasefile=/tmp/leases --pid-file=/tmp/dnsmasq.pid
/opt/routerkvm/bin/routerkvm launch >/tmp/viewer.log 2>&1 & viewer=$!
/opt/routerkvm/bin/rk-target-supervisor >/tmp/supervisor.log 2>&1 & supervisor=$!
trap 'kill "$supervisor" "$viewer" 2>/dev/null || true' EXIT
sleep 10
printf '%s\n' '--- viewer ---'
cat /tmp/viewer.log
printf '%s\n' '--- supervisor ---'
cat /tmp/supervisor.log
printf '%s\n' '--- leases ---'
cat /tmp/leases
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
lease=$(awk 'NR==1 {print $3}' /tmp/leases)
[ -n "$lease" ]
password=$(cat /opt/routerkvm/config/first-login.txt)
request() { ip netns exec client curl --noproxy '*' -ksS --max-time 4 "$@"; }
mgmt=https://192.168.77.1:9443
target=https://$lease
code=$(request -o /tmp/login-body -w '%{http_code}' -c /tmp/mgmt.cookie -H "Origin: $mgmt" -H 'Content-Type: application/json' --data "{\"password\":\"$password\"}" "$mgmt/auth/login-local")
[ "$code" = 200 ] || { echo "FAIL management login HTTP $code"; cat /tmp/login-body; exit 1; }
request -b /tmp/mgmt.cookie "$mgmt/routerkvm/targets" >/tmp/directory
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
kill "$supervisor"
wait "$supervisor" || true
code=$(request -o /dev/null -w '%{http_code}' "$mgmt/flint/status")
[ "$code" = 401 ] || { echo "FAIL management recovery HTTP $code (expected 401)"; exit 1; }
ip netns del client
ip link del labclient 2>/dev/null || true
[ -z "$(ip netns list)" ] || { echo 'FAIL leftover target namespace'; ip netns list; exit 1; }
if ip link show "$hostif" >/dev/null 2>&1; then echo 'FAIL leftover target veth'; exit 1; fi
echo 'PASS management recovery and target cleanup'
