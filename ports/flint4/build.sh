#!/bin/sh
# Run from the Mac (node/npm, Go >=1.24, clang, ld.lld). Never run on the router.
set -eu
cd "$(dirname "$0")/../.."
out="$PWD/.flint-build"; mkdir -p "$out/bin"
(cd ui; npm ci --no-fund --no-audit --ignore-scripts; VITE_FLINT_VIEW_ONLY=1 npm run build:device)
tags=jetkvm_openwrt,nomsgpack,netgo,osusergo,routerkvm_passthrough
python3 ports/flint4/check-capabilities.py
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go list -tags "$tags" -deps ./cmd > "$out/release-deps.txt"
if grep -E '^(image/(jpeg|png|gif|draw)|github.com/jetkvm/kvm/internal/native)$' "$out/release-deps.txt"; then
 echo "RouterKVM must not include server-side image processing" >&2; exit 1
fi
go test -count=1 ./internal/vnc
go test -tags "$tags" -race -count=1 . ./ports/flint4/service
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go vet -tags "$tags" ./cmd ./ports/flint4/service .
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -tags "$tags" -trimpath -ldflags="-s -w -X github.com/jetkvm/kvm.ProfileRevision=$(git rev-parse HEAD)" -o "$out/bin/routerkvm" ./cmd
go build -trimpath -o "$out/bin/flint-hash-mac" ./cmd/flint-password-hash
clang -target aarch64-linux-gnu -O2 -ffreestanding -fno-stack-protector -c ports/flint4/capture/ugreen.c -o "$out/cap.o"
ld.lld -static -s -o "$out/bin/ugreen-capture" "$out/cap.o"
exec sh ports/flint4/package.sh

