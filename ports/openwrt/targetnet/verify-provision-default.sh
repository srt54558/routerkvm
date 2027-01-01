#!/bin/sh
# Isolated filesystem and command fixtures; never modifies host networking.
set -eu
root=$(mktemp -d); trap 'rm -rf "$root"' EXIT
mkdir -p "$root/bin" "$root/sys/class/net/br-lan/bridge" "$root/sys/module/veth" "$root/config"
for cmd in ip udhcpc; do printf '#!/bin/sh\nexit 0\n' > "$root/bin/$cmd"; done
printf '#!/bin/sh\necho br-lan\n' > "$root/bin/jsonfilter"
printf '#!/bin/sh\nexit 0\n' > "$root/bin/chown"
touch "$root/ingress"; chmod +x "$root/ingress" "$root/bin/"*
sed "s|/opt/routerkvm/bin/rk-target-ingress|$root/ingress|" "$(dirname "$0")/provision-default.sh" > "$root/provision"
printf 'CONFIG_NET_NS=y\n' | gzip > "$root/kernel.gz"
printf '3\n' > "$root/sys/class/net/br-lan/addr_assign_type"
printf '02:11:22:33:44:55\n' > "$root/sys/class/net/br-lan/address"
export PATH="$root/bin:$PATH"
run() { sh "$root/provision" "$root/config" "$root/sys" "$root/kernel.gz"; }
run
[ "$(cat "$root/config/target-net.json")" = '{"enabled":true,"slots":["default"],"ports":[443]}' ]
printf '%s\n' '{"enabled":false,"slots":[],"ports":[443]}' > "$root/config/target-net.json"
run
[ "$(cat "$root/config/target-net.json")" = '{"enabled":false,"slots":[],"ports":[443]}' ]
rm "$root/config/target-net.json"
for kind in 0 1 2; do
 printf '%s\n' "$kind" > "$root/sys/class/net/br-lan/addr_assign_type"
 run
 [ ! -e "$root/config/target-net.json" ]
done
printf '3\n' > "$root/sys/class/net/br-lan/addr_assign_type"
printf 'CONFIG_NET_NS=n\n' | gzip > "$root/kernel.gz"
run
[ ! -e "$root/config/target-net.json" ]
printf 'CONFIG_NET_NS=y\n' | gzip > "$root/kernel.gz"
rmdir "$root/sys/module/veth"
run
[ ! -e "$root/config/target-net.json" ]
ln -s "$root/missing" "$root/config/target-net.json"
run
[ -L "$root/config/target-net.json" ]
echo 'PASS: fresh default, preference preservation and prerequisite fallback'
