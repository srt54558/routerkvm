#!/bin/sh
# Stage, verify and replace only a previous unmodified installation of this port.
# Keeps the previous program files (no credentials) in a private rollback dir.
set -eu; umask 077; cd "$(dirname "$0")/../.."
SSH='ssh -o BatchMode=yes -o StrictHostKeyChecking=yes router'
$SSH 'set -eu; cd /opt/jetkvm-flint; test "$(cat PORT-ID)" = jetkvm-flint4-view-only-v1; if test -L /etc/init.d/jetkvm-flint; then test "$(readlink /etc/init.d/jetkvm-flint)" = /opt/jetkvm-flint/jetkvm-flint.init; fi; cmp -s /etc/init.d/jetkvm-flint jetkvm-flint.init; sha256sum -c SHA256SUMS >/dev/null'
dst=$($SSH 'umask 077; mktemp -d /opt/.jetkvm-flint-update.XXXXXXXX')
case "$dst" in /opt/.jetkvm-flint-update.????????) ;; *) exit 1 ;; esac
sum=$(shasum -a 256 .flint-build/release.tar.gz | cut -d' ' -f1)
$SSH "cat > '$dst/payload.tgz'" < .flint-build/release.tar.gz
$SSH "set -eu; umask 077; cd '$dst'; printf '%s  payload.tgz\n' '$sum' | sha256sum -c -; mkdir app; tar xzf payload.tgz -C app; cd app; test \"\$(cat PORT-ID)\" = jetkvm-flint4-view-only-v1; sha256sum -c SHA256SUMS >/dev/null
chown -R 0:0 .; find . -type d -exec chmod 755 {} \\;; find . -type f -exec chmod 644 {} \\;; chmod 755 bin/* jetkvm-flint.init uninstall.sh; cd ..; rm payload.tgz
/etc/init.d/jetkvm-flint stop
mv -T /opt/jetkvm-flint previous; mv previous/config app/config; mv -T app /opt/jetkvm-flint
cp /opt/jetkvm-flint/jetkvm-flint.init "$dst/init.new"; chmod 755 "$dst/init.new"; mv -fT "$dst/init.new" /etc/init.d/jetkvm-flint
/etc/init.d/jetkvm-flint start; printf '%s\n' 'Previous program retained in $dst/previous (no credentials).'"

