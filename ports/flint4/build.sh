#!/bin/sh
# Run from the Mac (node/npm, Go >=1.24, clang, ld.lld). Never run on the router.
set -eu
cd "$(dirname "$0")/../.."
out="$PWD/.flint-build"; mkdir -p "$out/bin"
(cd ui; npm ci --no-fund --no-audit --ignore-scripts; VITE_FLINT_VIEW_ONLY=1 npm run build:device)
(cd ports/flint4/service; go test -race -count=1 ./...; GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go vet ./...; GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$out/bin/jetkvm-flint" .)
clang -target aarch64-linux-gnu -O2 -ffreestanding -fno-stack-protector -c ports/flint4/capture/ugreen.c -o "$out/cap.o"
ld.lld -static -s -o "$out/bin/ugreen-capture" "$out/cap.o"
exec sh ports/flint4/package.sh

