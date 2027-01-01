const assert = require("node:assert/strict"),
  path = require("node:path"),
  fs = require("node:fs"),
  { chromium, webkit } = require("../../ui/node_modules/playwright");
(async () => {
  const u = new URL(process.env.ROUTERKVM_TEST_URL);
  if (u.hostname !== "127.0.0.1" || u.protocol !== "https:")
    throw Error("local TLS fixture required");
  const leaf = new (require("node:crypto").X509Certificate)(
    fs.readFileSync(process.env.ROUTERKVM_TEST_CERT),
  );
  const pin = require("node:crypto")
    .createHash("sha256")
    .update(leaf.publicKey.export({ type: "spki", format: "der" }))
    .digest("base64");
  const phone = process.env.TEST_WEBKIT === "1",
    b = await (phone ? webkit : chromium).launch({
      executablePath: phone
        ? process.env.PW_WEBKIT_PATH || undefined
        : "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
      headless: true,
      ...(phone ? {} : { args: ["--ignore-certificate-errors-spki-list=" + pin] }),
    });
  try {
    const p = await b.newPage({
        viewport: phone ? { width: 390, height: 844 } : { width: 1440, height: 900 },
        isMobile: phone,
        hasTouch: phone,
        ignoreHTTPSErrors: true,
        reducedMotion: "reduce",
      }),
      decisions = [],
      errors = [];
    p.setDefaultTimeout(7500);
    p.on("pageerror", (e) => errors.push(String(e)));
    let pending = null;
    await p.route("**/routerkvm/hid/status?*", (r) =>
      r.fulfill({ json: { paired: true, absolute: true } }),
    );
    await p.route("**/routerkvm/hid/review?*", (r) => {
      if (r.request().method() === "POST") {
        let d = r.request().postDataJSON();
        decisions.push(d);
        pending = d.navigation
          ? { id: "nav", slot: "default", until: "future", remaining: 8, tokenId: "maintenance" }
          : null;
      }
      return r.fulfill({ json: pending || {} });
    });
    await p.addInitScript(() => {
      const Native = window.WebSocket;
      window.framesSent = [];
      window.hidSockets = [];
      window.WebSocket = class extends Native {
        constructor(url, ...rest) {
          if (new URL(url).pathname !== "/routerkvm/hid/control") return new Native(url, ...rest);
          const mock = {
            readyState: 0,
            bufferedAmount: 0,
            send(bytes) {
              window.framesSent.push(Array.from(bytes));
              setTimeout(() => mock.onmessage?.({ data: new Uint8Array([0]).buffer }), 0);
            },
            close() {
              mock.readyState = 3;
              mock.onclose?.();
            },
          };
          window.hidSockets.push(String(url));
          setTimeout(() => {
            mock.readyState = 1;
            mock.onopen?.();
          }, 5);
          return mock;
        }
      };
    });

    const shot = async (n) => {
      let dir = process.env.INPUT_SHOTS;
      if (dir) {
        fs.mkdirSync(dir, { recursive: true });
        await p.waitForTimeout(500); // Wait for upstream sheet/portal paint before saving evidence.
        await p.screenshot({
          animations: "disabled",
          path: path.join(dir, (phone ? "phone" : "desktop") + "-" + n + ".png"),
        });
      }
    };
    console.log("browser started");
    await p.goto(u.href);
    await p.locator("input[name=password]").fill("local-fixture-password");
    await p.getByRole("button", { name: /^log in$/i }).click();
    await p.locator('[data-testid="flint-hdmi"][data-painted="true"]').waitFor();
    await p.waitForTimeout(600);
    const action = async (name) => {
      const btn = p.getByRole("button", { name, exact: true }).filter({ visible: true }).first();
      if (await btn.isVisible()) {
        await btn.click();
        return;
      }
      await p
        .getByRole("button", { name: /^More( actions)?$/i })
        .filter({ visible: true })
        .first()
        .click();
      await p.getByRole("menuitem", { name, exact: true }).click();
    };
    console.log("fixture video playing");
    await action("Take control");
    const screen = p.getByRole("application");
    await screen.press("ArrowUp");
    await screen.click();
    let frames = await p.evaluate(() => window.framesSent);
    assert(
      frames.some((r) => r[0] === 5 && r[1] === 82 && r[2] === 1) &&
        frames.some((r) => r[0] === 5 && r[1] === 82 && r[2] === 0),
    );
    assert(frames.some((r) => r[0] === 3 && r[9] === 1));
    assert.deepEqual(
      (await p.evaluate(() => window.hidSockets)).map((v) => new URL(v).search),
      ["?slot=default&monitor=primary"],
    );
    console.log("control routed");
    await action("Input tools");
    await p.getByText("Repeat boot key", { exact: true }).waitFor();
    await shot("tools");
    await p.keyboard.press("Escape");
    await screen.click();
    await action("Paste text");
    const paste = p.getByRole("dialog").locator("textarea");
    await paste.fill("Ax");
    await shot("paste");
    let panel = p.getByRole("dialog");
    await panel.getByRole("button").last().click();
    await p.waitForTimeout(550);
    frames = await p.evaluate(() => window.framesSent);
    assert(frames.some((r) => r[0] === 2 && r[1] === 2 && r[2] === 4));
    assert(frames.some((r) => r[0] === 2 && r[2] === 27));
    assert(!frames.some((r) => r[0] === 2 && r.slice(2).includes(40)));
    console.log("paste qualified");
    await action("Release control");
    pending = {
      id: "test",
      slot: "default",
      tokenId: "maintenance",
      summary: "Move pointer to 20,30",
      navigation: true,
    };
    await p.getByText("Allow device input?").waitFor();
    await shot("review");
    await p.getByRole("checkbox", { name: /Allow brief navigation/ }).check();
    await p.getByRole("button", { name: "Allow navigation", exact: true }).click();
    await p.getByRole("button", { name: "Stop now" }).waitFor();
    await shot("agent");
    await p.getByRole("button", { name: "Stop now" }).click();
    await p.waitForTimeout(150);
    assert(decisions[0]?.navigation && decisions[1]?.stop);
    assert.deepEqual(errors, []);
    console.log(
      "PASS manual ownership, key/pointer, original paste, approval/stop",
      phone ? "phone WebKit" : "desktop Chrome",
    );
  } finally {
    await b.close();
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
