#!/bin/sh
# Run the pinned r10 dependency/browser image with *this* immutable source tree,
# not the artwork or JS from the image. No LAN, host state or Docker API access.
set -eu
cd "$(dirname "$0")/../.."
revision=${1:-HEAD}
git rev-parse --verify "${revision}^{commit}"
image=${ROUTERKVM_QA_BROWSER_IMAGE:-routerkvm-r10-ui-regression:local}
docker image inspect "$image" --format '{{.Id}}'
git archive "$revision" ui internal | docker run --rm -i --network none --shm-size=1g --cap-drop ALL --security-opt=no-new-privileges "$image" sh -ec '
 dir=$(mktemp -d)
 tar -xf - -C "$dir"
 cd "$dir/ui"
 ln -s /work/ui/node_modules node_modules
 VITE_ROUTERKVM_VIEW_ONLY=0 node_modules/.bin/vite build --mode=device --emptyOutDir --outDir "$dir/stock" > "$dir/build.log" 2>&1 || { tail -30 "$dir/build.log"; exit 1; }
 JETKVM_STOCK_UI_DIR="$dir/stock" node tools/run-unit-tests.mjs
'
