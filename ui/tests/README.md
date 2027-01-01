# Stock and RouterKVM browser regression gates

Run the suite against **both profile paths**, not a RouterKVM bundle passed to
the stock signaling test. Most files bundle the real components against local
fixture stores. The stock HID/clipboard tests deliberately exercise the original
RTC transport; the RouterKVM Wake-on-LAN test exercises both variants. The
signaling lifecycle test additionally needs a built **stock JetKVM device** SPA.
A RouterKVM console intentionally never establishes that WebRTC connection.

After installing the locked UI dependencies and Playwright's browsers:

```sh
cd ui
npm run i18n:compile
stock=$(mktemp -d)
VITE_ROUTERKVM_VIEW_ONLY=0 ./node_modules/.bin/vite build --mode device --outDir "$stock"
JETKVM_STOCK_UI_DIR="$stock" npm run test:unit
```

All test fixtures use loopback and simulated devices. The paste test uses native
browser clipboard editing with a synthetic marker; use an isolated test desktop
or container, not a clipboard containing user content. Chromium and Playwright's
pinned Firefox are both required. On macOS, set `CHROME_BIN` to an installed
Chrome if the bundled Playwright Chromium is unavailable. A Firefox startup
failure is a missing environment gate, not evidence that paste does or does not
work. No aggregate URL on a real router, actual machine, or HID bridge is needed.

The RouterKVM production frontend is still built with `VITE_ROUTERKVM_VIEW_ONLY=1`.
Qualify its own stream, input, auth and target management with the port-specific
loopback browser fixtures as well; stock signaling success does not qualify those.
