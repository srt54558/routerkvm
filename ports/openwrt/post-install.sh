#!/bin/sh
# APK runs this only on a new install. Existing credentials always win.
set -eu
[ -z "${IPKG_INSTROOT:-}" ] || exit 0
base=/opt/routerkvm
test ! -L "$base" && test ! -L "$base/config" || exit 1
if [ -e /etc/init.d/jetkvm-flint ]; then
 echo "Existing JetKVM pilot detected. Migrate its credentials before starting RouterKVM." >&2
 exit 1
fi
if awk -F: '$3==64183||$3==64184{used=1} END{exit !used}' /etc/passwd /etc/group; then
 echo "RouterKVM service IDs are in use" >&2
 exit 1
fi
if [ ! -e "$base/config" ]; then
 "$base/bin/routerkvm" bootstrap
 "$base/bin/routerkvm" provision-new-auth
 # Failure to verify capabilities leaves management-only mode.
 "$base/bin/rk-target-provision-default" "$base/config" /sys /proc/config.gz || :
fi
test -f "$base/config/userdata/identity.json" || { echo "Existing RouterKVM identity needs recovery" >&2; exit 1; }
/etc/init.d/routerkvm enable
/etc/init.d/routerkvm start
echo "RouterKVM uses HTTPS on br-lan port 9443. For first login, read /opt/routerkvm/config/first-login.txt as root."
