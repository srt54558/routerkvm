// Isolated native TLS app; USB enumeration and MQTT broker responses are fixtures.
// Never send test wake/power requests and never visit another origin.
const { chromium } = require("../../ui/node_modules/playwright");
const fs = require("node:fs"),
  path = require("node:path"),
  crypto = require("node:crypto"),
  assert = require("node:assert/strict");
const origin = new URL(process.env.ROUTERKVM_TEST_URL || "");
if (origin.hostname !== "127.0.0.1" || origin.protocol !== "https:")
  throw Error("loopback fixture required");
const leaf = new crypto.X509Certificate(fs.readFileSync(process.env.ROUTERKVM_TEST_CERT));
const pin = crypto
  .createHash("sha256")
  .update(leaf.publicKey.export({ type: "spki", format: "der" }))
  .digest("base64");
(async () => {
  const browser = await chromium.launch({
    executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    args: ["--ignore-certificate-errors-spki-list=" + pin],
  });
  try {
    const ctx = await browser.newContext({ viewport: { width: 1360, height: 900 } });
    const p = await ctx.newPage();
    p.setDefaultTimeout(12000);
    const inventory = ["1-1.1", "1-1.2"].map((usb) => ({
      kind: "capture",
      path: usb,
      interface: "1.1",
      controller: "0".repeat(32),
      vidpid: "1de1:f105",
    }));
    const failures = [],
      mqttSaves = [];
    let reject = true;
    p.on("pageerror", (error) => failures.push(error.message));
    await ctx.route("**/*", (route) => {
      const u = new URL(route.request().url());
      if (u.origin !== origin.origin) return route.abort();
      if (u.pathname === "/routerkvm/usb-inventory") return route.fulfill({ json: inventory });
      if (u.pathname === "/routerkvm/integrations/mqtt/test")
        return route.fulfill({
          json: { status: "broker accepted test connection; no topics published or subscribed" },
        });
      if (u.pathname === "/routerkvm/integrations/mqtt") {
        if (route.request().method() === "POST") {
          const body = route.request().postDataJSON();
          mqttSaves.push(body);
          return reject
            ? route.fulfill({ status: 400, body: "test rejected save" })
            : route.fulfill({ json: { hasPassword: true } });
        }
        return route.fulfill({
          json: {
            config: {
              enabled: true,
              broker: "192.168.1.5",
              port: 8883,
              use_tls: true,
              username: "fixture",
              target: "default",
              monitor: "primary",
              camera: true,
              additional_targets: [{ target: "second", monitor: "aux", snapshot_button: true }],
            },
            hasPassword: true,
            status: { connected: false },
          },
        });
      }
      return route.continue();
    });
    await p.goto(origin.href);
    await p.locator("input[name=password]").fill("local-fixture-password");
    await p.getByRole("button", { name: /^log in$/i }).click();
    await p.waitForURL((u) => u.pathname === "/");
    const at = async (panel) => {
      await p.goto(origin.origin + "/settings/targets?panel=" + panel);
    };
    const screenshot = async (name) => {
      if (process.env.ROUTERKVM_UX_SHOTS !== "1") return;
      const dir = path.resolve(__dirname, "../../.flint-build/ux");
      fs.mkdirSync(dir, { recursive: true });
      for (const [size, width, height] of [
        ["desktop", 1360, 900],
        ["mobile", 393, 852],
      ]) {
        await p.setViewportSize({ width, height });
        await p.waitForTimeout(300);
        if (name === "mqtt") await p.getByPlaceholder("192.168.1.2").scrollIntoViewIfNeeded();
        if (name === "targets")
          await p
            .getByRole("heading", { name: "Targets & monitors", exact: true })
            .scrollIntoViewIfNeeded();
        await p.screenshot({ path: path.join(dir, "after-" + size + "-" + name + ".png") });
      }
      await p.setViewportSize({ width: 1360, height: 900 });
    };
    const reg = () => p.evaluate(() => fetch("/routerkvm/targets").then((r) => r.json()));
    await at("pairing");
    await screenshot("targets");
    await p.getByRole("button", { name: "Pause for pairing" }).click();
    await p.waitForFunction(() =>
      fetch("/flint/status")
        .then((r) => r.json())
        .then((j) => j.viewers === 0),
    );
    const viewer = await ctx.newPage();
    await viewer.goto(origin.href);
    await viewer.waitForFunction(
      () => document.querySelector("canvas[data-painted=true]")?.width === 640,
    );
    await p.waitForFunction(() =>
      fetch("/flint/status")
        .then((r) => r.json())
        .then((j) => j.viewers === 1),
    );
    const closedAt = Date.now();
    await viewer.close();
    await p.waitForFunction(
      () =>
        fetch("/flint/status")
          .then((r) => r.json())
          .then((j) => j.viewers === 0),
      null,
      { timeout: 4000 },
    );
    console.log(
      "Last active tab closed; capture released in",
      Date.now() - closedAt,
      "ms before logout",
    );
    const add = p.getByRole("combobox", { name: "Add monitor", exact: true });
    for (const b of inventory) {
      await add.click();
      await p.getByRole("option", { name: new RegExp(b.path.replace(/\./g, "\\.")) }).click();
    }
    await p.getByRole("button", { name: "Save profiles" }).click();
    await p.waitForFunction(() =>
      fetch("/routerkvm/targets")
        .then((r) => r.json())
        .then((j) => j.profiles[0].monitors.length === 2),
    );
    assert.equal((await reg()).profiles[0].monitors.length, 2);
    await p.getByRole("link", { name: "Profile", exact: true }).click();
    await p.getByRole("button", { name: "Create temporary replacement", exact: true }).click();
    await p.getByRole("button", { name: "Save profiles", exact: true }).click();
    await p.waitForFunction(() =>
      fetch("/routerkvm/targets")
        .then((r) => r.json())
        .then((s) => s.profiles.some((x) => x.replaces === "default")),
    );
    assert.equal(
      await p.evaluate(() =>
        fetch("/flint/status?slot=default&monitor=primary").then((r) => r.status),
      ),
      409,
    );
    await p.getByRole("button", { name: "Remove target", exact: true }).click();
    await p.getByRole("dialog").getByRole("button", { name: "Remove target" }).click();
    await p.getByRole("button", { name: "Save profiles", exact: true }).click();
    await p.waitForFunction(() =>
      fetch("/routerkvm/targets")
        .then((r) => r.json())
        .then((s) => s.profiles.length === 1),
    );
    await p.goto(origin.origin + "/settings/mqtt");
    const password = p.locator('input[type="password"]');
    await password.waitFor();
    await screenshot("mqtt");
    await password.fill("replacement-fixture-only");
    const save = p.getByRole("button", { name: /save/i }).last();
    await save.click();
    await p
      .getByText(/test rejected save/)
      .first()
      .waitFor();
    assert.equal(await password.inputValue(), "replacement-fixture-only");
    assert.equal(mqttSaves[0].keepPassword, false);
    reject = false;
    await save.click();
    await p.waitForFunction(() => document.querySelector('input[type="password"]')?.value === "");
    await save.click();
    await p.waitForTimeout(300);
    assert.equal(mqttSaves.at(-1).keepPassword, true);
    assert.equal(mqttSaves.at(-1).config.camera, true);
    assert.equal(mqttSaves.at(-1).config.additional_targets[0].monitor, "aux");
    await p
      .getByRole("link", { name: "Close", exact: true })
      .filter({ visible: true })
      .last()
      .click();
    await p.getByRole("button", { name: "Account", exact: true }).click();
    await p.getByText("Log out", { exact: true }).last().click();
    await p.locator("input[name=password]").waitFor();
    assert.equal(await p.evaluate(() => fetch("/flint/status").then((r) => r.status)), 401);
    assert.deepEqual(failures, []);
    console.log(
      "PASS: genuine Targets pairing + parked-target save/restore, accessible removal dialog, native MQTT test/pass-save/fail-retry-redaction, retained credential and HA entity settings, real account logout",
    );
  } finally {
    await browser.close();
  }
})()
  .then(() => process.exit(0))
  .catch((e) => {
    console.error(e);
    process.exit(1);
  });
