#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."; out="$PWD/.flint-build"
stage=$(mktemp -d "$out/package.XXXXXXXX"); trap 'rm -rf "$stage"' EXIT
mkdir "$stage/bin" "$stage/static"
cp "$out/bin/routerkvm" "$out/bin/ugreen-capture" "$stage/bin/"
cp -R static/assets "$stage/static/assets"
cp static/index.html "$stage/static/"
cp ports/flint4/platform.example.json ports/flint4/routerkvm.init "$stage/"
printf '%s\n' 'routerkvm-native-v2' > "$stage/PORT-ID"
(cd "$stage"; chmod 755 bin/* routerkvm.init; python3 - <<'PY'
from pathlib import Path
import hashlib
files=sorted(p for p in Path('.').rglob('*') if p.is_file())
Path('SHA256SUMS').write_text(''.join(f'{hashlib.sha256(p.read_bytes()).hexdigest()}  {p}\n' for p in files))
PY
COPYFILE_DISABLE=1 tar --no-xattrs --no-acls --no-fflags -czf "$out/release.tar.gz.new" .)
mv "$out/release.tar.gz.new" "$out/release.tar.gz"
shasum -a 256 "$out/release.tar.gz"

