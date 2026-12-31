#!/bin/sh
set -eu
[ -z "${IPKG_INSTROOT:-}" ] || exit 0
if /etc/init.d/routerkvm running; then /etc/init.d/routerkvm restart; fi
