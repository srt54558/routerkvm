#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."; out="$PWD/.flint-build"
stage=$(mktemp -d "$out/package.XXXXXXXX"); trap 'rm -rf "$stage"' EXIT
mkdir "$stage/bin" "$stage/static"
cp "$out/bin/jetkvm-flint" "$out/bin/ugreen-capture" "$stage/bin/"
cp -R static/assets "$stage/static/assets"
for f in index.html favicon.ico favicon.svg favicon-96x96.png apple-touch-icon.png site.webmanifest web-app-manifest-192x192.png web-app-manifest-512x512.png; do cp "static/$f" "$stage/static/"; done
cp ports/flint4/jetkvm-flint.init ports/flint4/uninstall.sh "$stage/"
printf '%s\n' 'jetkvm-flint4-view-only-v1' > "$stage/PORT-ID"
(cd "$stage"; chmod 755 bin/* jetkvm-flint.init uninstall.sh; python3 - <<'PY'
from pathlib import Path
import hashlib
files=sorted(p for p in Path('.').rglob('*') if p.is_file())
Path('SHA256SUMS').write_text(''.join(f'{hashlib.sha256(p.read_bytes()).hexdigest()}  {p}\n' for p in files))
PY
COPYFILE_DISABLE=1 tar --no-xattrs --no-acls --no-fflags -czf "$out/release.tar.gz.new" .)
mv "$out/release.tar.gz.new" "$out/release.tar.gz"
shasum -a 256 "$out/release.tar.gz"

