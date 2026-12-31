#!/bin/bash
# Double-click on the Mac. Copies the password only after verifying the SSH-fetched
# leaf certificate and the exact LAN destination. No tunnel; actual video goes
# straight from the router to the browser. No trust-store modifications.
set -eu
candidate="$(dirname "$0")/Flint-access"
if [[ ! -f "$candidate/password.txt" ]]; then candidate="$(dirname "$0")/../../../Flint-access"; fi
[[ -f "$candidate/password.txt" && -f "$candidate/router-viewer.crt" ]]
url=https://10.20.10.1:9443
/usr/bin/curl --noproxy '*' --cacert "$candidate/router-viewer.crt" --silent --show-error --fail --max-time 4 "$url/device/status" >/dev/null
tr -d '\n' < "$candidate/password.txt" | /usr/bin/pbcopy
printf '%s\n' 'RouterKVM password copied. Paste it into the local login form.' 'On first connection compare the certificate SHA-256 fingerprint:'
/usr/bin/openssl x509 -in "$candidate/router-viewer.crt" -noout -fingerprint -sha256
/usr/bin/open "$url/"

