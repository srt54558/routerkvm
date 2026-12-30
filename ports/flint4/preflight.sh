#!/bin/sh
# A read-only preflight. Run with ssh router sh -s < preflight.sh.
set -eu
fail(){ echo "JetKVM preflight: $*" >&2; exit 1; }
no_path(){ [ ! -e "$1" ] && [ ! -L "$1" ] || fail "path exists: $1"; }
[ "$(id -u)" = 0 ] || fail "not the router administrator"
[ "$(cat /proc/sys/kernel/hostname)" = GL-BE14000 ] || fail "wrong target"
ipinfo=$(ip -4 addr show dev br-lan) || fail "can't inspect br-lan"
printf '%s\n' "$ipinfo" | grep -q 'inet 10.20.10.1/24 ' || fail "wrong management subnet"
no_path /opt/jetkvm-flint; no_path /etc/init.d/jetkvm-flint; no_path /var/run/jetkvm-flint
listens=$(netstat -lnt) || fail "can't inspect listening sockets"
printf '%s\n' "$listens" | awk 'BEGIN{n=0} /^tcp/{n++;if ($4 ~ /:9443$/)used=1} END{exit (n==0||used)}' || fail "port 9443 occupied or unverifiable"
# Any local UID, primary/supplemental GID that overlaps would invalidate isolation.
[ -s /etc/passwd ] && [ -s /etc/group ] || fail "account database unavailable"
awk -F: 'function reserved(x){return x=="64183"||x=="64184"} reserved($3)||(FILENAME=="/etc/passwd"&&reserved($4)){bad=1} END{exit bad?1:0}' /etc/passwd /etc/group || fail "reserved account ID occupied"
# Processes can exit while procfs is walked. Require real status records; IDs
# include real, effective, saved, fs and supplementary identities, not just names.
procs=$(grep -hE '^(Uid|Gid|Groups):' /proc/[0-9]*/status 2>/dev/null || :)
printf '%s\n' "$procs" | awk '/^Uid:/{u++} /^Gid:/{g++} {for(i=2;i<=NF;i++) if($i==64183||$i==64184)bad=1} END{exit (!u||!g||bad)?1:0}' || fail "reserved process ID occupied or unverifiable"
[ -x /usr/bin/openssl ] || fail "OpenSSL unavailable"
echo "Preflight passed: GL-BE14000; isolated port, identities and paths free."

