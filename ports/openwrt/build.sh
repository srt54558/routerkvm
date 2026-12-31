#!/bin/sh
# Run from the Mac (node/npm, Go >=1.24, clang, ld.lld). Never run on the router.
set -eu
cd "$(dirname "$0")/../.."
out="$PWD/.flint-build"; mkdir -p "$out/bin"
(cd ui; npm ci --no-fund --no-audit --ignore-scripts; VITE_ROUTERKVM_VIEW_ONLY=1 npm run build:device)
tags=jetkvm_openwrt,nomsgpack,netgo,osusergo,routerkvm_passthrough
python3 ports/openwrt/check-capabilities.py
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go list -tags "$tags" -deps ./cmd > "$out/release-deps.txt"
if grep -E '^(image/(jpeg|png|gif|draw)|github.com/jetkvm/kvm/internal/native)$' "$out/release-deps.txt"; then
 echo "RouterKVM must not include server-side image processing" >&2; exit 1
fi
go test -count=1 ./internal/vnc
go test -tags "$tags" -race -count=1 . ./ports/openwrt/...
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go vet -tags "$tags" ./cmd ./ports/openwrt/service .
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -tags "$tags" -trimpath -ldflags="-s -w -X github.com/jetkvm/kvm.ProfileRevision=$(git rev-parse HEAD)" -o "$out/bin/routerkvm" ./cmd
mkdir -p "$out/helpers"
rm -f "$out/helpers/"*-capture
for src in ports/openwrt/capture/*/main.c; do
 name=$(basename "$(dirname "$src")")
 clang -target aarch64-linux-gnu -O2 -ffreestanding -fno-stack-protector -c "$src" -o "$out/cap.o"
 ld.lld -static -s -o "$out/helpers/$name-capture" "$out/cap.o"
done
exec sh ports/openwrt/package.sh
