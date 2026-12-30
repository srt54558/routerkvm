#!/bin/sh
# First-time, non-overwriting install to the verified Flint 4. Starts a removable
# pilot only; enable boot startup after the authenticated stream passes live tests.
set -eu; umask 077
cd "$(dirname "$0")/../.."
SSH='ssh -o BatchMode=yes -o StrictHostKeyChecking=yes router'
a=../Flint-access
test -r .flint-build/release.tar.gz; test -x .flint-build/bin/flint-hash-mac
$SSH sh -s < ports/flint4/preflight.sh
# Generate the upstream bcrypt verifier on the Mac; no plaintext crosses SSH.
test ! -L "$a"; if [ ! -e "$a" ]; then mkdir -m 700 "$a"; fi
test -d "$a"; test ! -L "$a"; chmod 700 "$a"
test ! -L "$a/password.txt"; if [ ! -e "$a/password.txt" ]; then openssl rand -hex 32 > "$a/password.txt"; fi
test -f "$a/password.txt"; test ! -L "$a/password.txt"; chmod 600 "$a/password.txt"
grep -Eq '^[0-9a-f]{64}$' "$a/password.txt"
remote=$($SSH 'umask 077; mktemp -d /opt/.jetkvm-flint-stage.XXXXXXXX')
case "$remote" in /opt/.jetkvm-flint-stage.????????) ;; *) exit 1 ;; esac
digest=$(shasum -a 256 .flint-build/release.tar.gz | cut -d' ' -f1)
$SSH "cat > '$remote/payload.tgz'" < .flint-build/release.tar.gz
verifier=$(mktemp); trap 'rm -f "$verifier"' EXIT
.flint-build/bin/flint-hash-mac < "$a/password.txt" > "$verifier"
$SSH "cat > '$remote/verifier'" < "$verifier"
$SSH "set -eu; umask 077; cd '$remote'; printf '%s  payload.tgz\n' '$digest' | sha256sum -c -; mkdir app; tar xzf payload.tgz -C app; cd app; sha256sum -c SHA256SUMS > /dev/null
test \"\$(cat PORT-ID)\" = jetkvm-flint4-view-only-v1
chown -R 0:0 .; find . -type d -exec chmod 755 {} \\;; find . -type f -exec chmod 644 {} \\;; chmod 755 bin/* jetkvm-flint.init uninstall.sh
mkdir -m 750 config; chown 0:64183 config; mv ../verifier config/password.bcrypt
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -sha256 -nodes -days 365 -subj '/CN=JetKVM Flint 4' -addext 'subjectAltName=IP:10.20.10.1' -addext 'basicConstraints=critical,CA:FALSE' -addext 'extendedKeyUsage=serverAuth' -keyout config/server.key -out config/server.crt >/dev/null 2>&1
chown 0:64183 config/*; chmod 640 config/server.key config/password.bcrypt; mkdir -m 700 config/userdata; chown 64183:64183 config/userdata; chmod 644 config/server.crt
cd ..; test ! -e /opt/jetkvm-flint; mv -T app /opt/jetkvm-flint; cp /opt/jetkvm-flint/jetkvm-flint.init /etc/init.d/jetkvm-flint; chmod 755 /etc/init.d/jetkvm-flint
rm payload.tgz; cd /; rmdir '$remote'; /etc/init.d/jetkvm-flint start"
$SSH 'cat /opt/jetkvm-flint/config/server.crt' > "$a/router-viewer.crt"
openssl x509 -in "$a/router-viewer.crt" -noout -sha256 -fingerprint
printf '%s\n' 'Pilot URL: https://10.20.10.1:9443/ (main LAN only).' 'Access password is in ../Flint-access/password.txt on this Mac.'

