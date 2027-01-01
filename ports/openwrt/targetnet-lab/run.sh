#!/bin/sh
# Builds a disposable image; the test container has no network or host mounts.
set -eu
cd "$(dirname "$0")"
docker build -t routerkvm-targetnet-lab:local .
exec docker run --rm --network none --cap-drop ALL --cap-add NET_ADMIN --cap-add NET_RAW --cap-add SYS_ADMIN --cap-add SETGID routerkvm-targetnet-lab:local
