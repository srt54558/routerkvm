// Offline-only React fixture. Simulates WebSocket ACKs; no router or target access.
const path = require("node:path"),
  http = require("node:http"),
  assert = require("node:assert/strict");
const ui = path.resolve(__dirname, "../../ui"),
  esbuild = require(path.join(ui, "node_modules/esbuild-wasm")),
  { chromium, webkit } = require(path.join(ui, "node_modules/playwright"));
(async () => {
  const fixture = `
import React from "react";import {createRoot} from "react-dom/client";import {MemoryRouter} from "react-router";
import ManualInput from "./src/routerkvm/ManualInput";import {useVideoStore} from "./src/hooks/stores";import {useRouterKVMTransport} from "./src/routerkvm/transport";
useVideoStore.getState().setSize(1920,1080);useRouterKVMTransport.setState({localFrame:true,status:"streaming"});
createRoot(document.getElementById("root")).render(<MemoryRouter><div style={{position:"relative",width:640,height:480}}><canvas data-testid="flint-hdmi" width={1920} height={1080} style={{width:640,height:480,objectFit:"contain"}}/><ManualInput/></div></MemoryRouter>);
`;
  const built = await esbuild.build({
    absWorkingDir: ui,
    stdin: { contents: fixture, loader: "tsx", resolveDir: ui },
    tsconfig: "tsconfig.app.json",
    bundle: true,
    plugins: [
      {
        name: "fixture-video-store",
        setup(b) {
          b.onResolve({ filter: /^(@hooks\/stores|\.\/src\/hooks\/stores|\.\/stores)$/ }, () => ({
            path: "store",
            namespace: "fixture",
          }));
          b.onLoad({ filter: /.*/, namespace: "fixture" }, () => ({
            resolveDir: ui,
            contents:
              'import {create} from "zustand"; export const hidKeyBufferSize=6; export const useVideoStore=create(set=>({width:0,height:0,setSize:(width,height)=>set({width,height})}));',
          }));
        },
      },
    ],
    jsx: "automatic",
    platform: "browser",
    write: false,
    define: { "import.meta.env": "{}", "process.env.NODE_ENV": '"production"' },
  });
  const js = built.outputFiles[0].text;
  let review = null;
  const decisions = [];
  const s = http.createServer((r, w) => {
    if (r.url === "/app.js") {
      w.writeHead(200, { "content-type": "text/javascript" });
      w.end(js);
    } else if (r.url.startsWith("/routerkvm/hid/status")) w.end('{"paired":true,"absolute":true}');
    else if (r.url.startsWith("/routerkvm/hid/review")) {
      if (r.method === "GET") w.end(JSON.stringify(review));
      else {
        let body = "";
        r.on("data", (b) => (body += b));
        r.on("end", () => {
          const d = JSON.parse(body);
          decisions.push(d);
          review = d.navigation
            ? { id: "fixture", slot: "fixture", tokenId: "operator", remaining: 7, until: "future" }
            : null;
          w.end("{}");
        });
      }
    } else
      w.end(
        '<style>.absolute{position:absolute}.inset-0{inset:0}.z-40{z-index:40}.top-2{top:0}.bottom-2{bottom:0}.right-2{right:0}</style><main id="root"></main><script src="/app.js"></script>',
      );
  });
  await new Promise((r) => s.listen(0, "127.0.0.1", r));
  try {
    const wk = process.argv.includes("--webkit"),
      b = await (wk ? webkit : chromium).launch(
        wk
          ? {
              headless: true,
              ...(process.env.PW_WEBKIT_PATH ? { executablePath: process.env.PW_WEBKIT_PATH } : {}),
            }
          : {
              headless: true,
              executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            },
      );
    try {
      const p = await b.newPage();
      await p.addInitScript(() => {
        window.framesSent = [];
        window.hidURLs = [];
        window.WebSocket = class {
          static OPEN = 1;
          readyState = 0;
          bufferedAmount = 0;
          constructor(url) {
            window.hidURLs.push(url);
            setTimeout(() => {
              this.readyState = 1;
              this.onopen?.();
            }, 5);
          }
          send(p) {
            window.framesSent.push(Array.from(p));
            setTimeout(() => this.onmessage?.({ data: new Uint8Array([0]).buffer }), 1);
          }
          close() {
            this.readyState = 3;
            this.onclose?.();
          }
        };
      });
      await p.goto("http://127.0.0.1:" + s.address().port + "/?slot=fixture");
      await p.getByRole("button", { name: "Take control", exact: true }).click();
      const area = p.getByRole("application");
      await area.waitFor();
      await area.press("ArrowUp");
      await area.click({ position: { x: 320, y: 240 } });
      let sent = await p.evaluate(() => window.framesSent);
      assert(
        sent.some((x) => x[0] === 5 && x[1] === 82 && x[2] === 1) &&
          sent.some((x) => x[0] === 5 && x[1] === 82 && x[2] === 0),
      );
      const press = sent.find((x) => x[0] === 3 && x[9] === 1);
      assert(press && press[3] === 64 && press[7] === 64);
      assert.match((await p.evaluate(() => window.hidURLs))[0], /slot=fixture/);
      await p.getByRole("button", { name: "Input tools" }).click();
      await p.getByLabel("Masked paste", { exact: false }).fill("Ax");
      await p.getByRole("button", { name: "Type into selected target" }).click();
      await p.getByText("Finished", { exact: true }).waitFor();
      sent = await p.evaluate(() => window.framesSent);
      assert(sent.some((x) => x[0] === 2 && x[1] === 2 && x[2] === 4));
      assert(sent.some((x) => x[0] === 2 && x[2] === 27));
      assert.equal(await p.getByLabel("Masked paste", { exact: false }).inputValue(), "");
      assert(!sent.some((x) => x[0] === 2 && x.slice(2).includes(40)));
      await p.getByRole("button", { name: "Release control", exact: false }).click();
      await p.getByRole("button", { name: "Take control", exact: true }).waitFor();
      review = {
        id: "fixture",
        slot: "fixture",
        tokenId: "operator",
        summary: "Move pointer to 20,30",
        navigation: true,
      };
      await p.getByRole("button", { name: "Allow pointer moves", exact: false }).click();
      await p.getByRole("button", { name: "Stop now" }).click();
      await p.waitForTimeout(100);
      assert(
        decisions[0]?.id === "fixture" &&
          decisions[0]?.navigation === true &&
          decisions[1]?.stop === true,
      );
      console.log(
        (wk ? "WebKit" : "Chrome") +
          " fixture: explicit per-slot ownership, key down/up, letterboxed pointer, masked typing and release verified",
      );
    } finally {
      await b.close();
    }
  } finally {
    s.closeAllConnections();
    s.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
