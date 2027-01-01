#!/bin/sh
set -eu
cd "$(dirname "$0")/../../.."
go_tool=${GO_TOOL:-../kvm/.flint-build/go-bottle/go/1.27.5/libexec/bin/go}
stage=$(mktemp -d "${TMPDIR:-/tmp}/rk-e2e.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT HUP INT TERM
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 "$go_tool" build -tags jetkvm_openwrt,nomsgpack,netgo,osusergo,routerkvm_passthrough -o "$stage/routerkvm" ./cmd
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 "$go_tool" build -o "$stage/rk-target-ingress" ./ports/openwrt/targetnet/cmd/rk-target-ingress
cp ports/openwrt/targetnet/supervisor.sh "$stage/rk-target-supervisor"
cp ports/openwrt/targetnet/lease-hook.sh "$stage/rk-target-net-lease-hook"
cp ports/openwrt/targetnet-lab/e2e.sh "$stage/e2e.sh"
mkdir "$stage/static"
cp static/index.html "$stage/static/"
cp -R static/assets "$stage/static/assets"
cat > "$stage/Dockerfile" <<'DOCKER'
FROM alpine:3.22
RUN apk add --no-cache iproute2 dnsmasq curl openssl
COPY routerkvm rk-target-ingress rk-target-supervisor rk-target-net-lease-hook /opt/routerkvm/bin/
COPY static /opt/routerkvm/static
COPY e2e.sh /e2e.sh
CMD ["/bin/sh", "/e2e.sh"]
DOCKER
docker build -t routerkvm-targetnet-e2e:local "$stage"
docker run --rm --network none --cap-drop ALL --cap-add SYS_ADMIN --cap-add NET_ADMIN --cap-add NET_RAW --cap-add SETGID --cap-add SETUID --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add FOWNER --cap-add KILL --cap-add NET_BIND_SERVICE routerkvm-targetnet-e2e:local
