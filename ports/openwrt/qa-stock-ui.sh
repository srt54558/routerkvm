#!/bin/sh
# Run the pinned r10 dependency/browser image with *this* immutable source tree,
# not the artwork or JS from the image. No LAN, host state or Docker API access.
set -eu
cd "$(dirname "$0")/../.."
revision=${1:-HEAD}
git rev-parse --verify "${revision}^{commit}"
image=${ROUTERKVM_QA_BROWSER_IMAGE:-routerkvm-r10-ui-regression:local}
docker image inspect "$image" --format '{{.Id}}'
cache=${ROUTERKVM_QA_INLANG_CACHE:-$PWD/ui/localization/jetKVM.UI.inlang/cache/plugins}
[ "$(shasum -a 256 "$cache/3iqhcwzwoyiqy" | cut -d' ' -f1)" = 85862f6305793b56bfd9afe5368b096e63fb2aeab38b7799c051517be3499c0b ]
[ "$(shasum -a 256 "$cache/38casrow8bosi" | cut -d' ' -f1)" = b22cf60eb28b3c8c3ce1fb6300611a0552f12d0d995d37c4dd2c96e3ad80c645 ]
git archive "$revision" ui internal | docker run -v "$cache:/inlang-plugins:ro" --rm -i --network none --shm-size=1g --cap-drop ALL --security-opt=no-new-privileges "$image" sh -ec '
 dir=$(mktemp -d)
 tar -xf - -C "$dir"
 cd "$dir/ui"
 ln -s /work/ui/node_modules node_modules
 mkdir -p localization/jetKVM.UI.inlang/cache/plugins
 cp /inlang-plugins/3iqhcwzwoyiqy /inlang-plugins/38casrow8bosi localization/jetKVM.UI.inlang/cache/plugins/
 VITE_ROUTERKVM_VIEW_ONLY=0 node_modules/.bin/vite build --mode=device --emptyOutDir --outDir "$dir/stock" > "$dir/build.log" 2>&1 || { tail -30 "$dir/build.log"; exit 1; }
 test -s localization/paraglide/messages/en.js
 grep -q login_welcome_back localization/paraglide/messages/en.js
 JETKVM_STOCK_UI_DIR="$dir/stock" node tools/run-unit-tests.mjs
'
