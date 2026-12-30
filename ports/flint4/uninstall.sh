#!/bin/sh
# Removes only this viewer installation. Stop instead if you want to keep it.
set -eu
d=/opt/jetkvm-flint
test "$(cat "$d/PORT-ID")" = jetkvm-flint4-view-only-v1
test ! -L /etc/init.d/jetkvm-flint
cmp -s /etc/init.d/jetkvm-flint "$d/jetkvm-flint.init"
/etc/init.d/jetkvm-flint disable
/etc/init.d/jetkvm-flint stop
rm /etc/init.d/jetkvm-flint
rm -f /var/run/jetkvm-flint/capture.sock
rmdir /var/run/jetkvm-flint 2>/dev/null || true
# Delete exactly the originally installed files and our generated keys. Keep any
# user-added files so uninstall never recursively deletes an unrelated addition.
cd "$d"
while read -r digest file; do case "$file" in static/*|bin/jetkvm-flint|bin/ugreen-capture|jetkvm-flint.init|uninstall.sh|PORT-ID) rm -f -- "$file";; esac; done < SHA256SUMS
rm -f SHA256SUMS config/server.key config/server.crt config/password.sha256 config/password.bcrypt config/userdata/kvm_config.json config/userdata/kvm_config.json.tmp
find . -depth -type d -empty -exec rmdir {} \; 2>/dev/null || true
cd /; rmdir "$d" 2>/dev/null || true

