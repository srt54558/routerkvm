// Isolated browser fixtures only: render the real bundle; no device or account access.
const fs = require("node:fs"),
  path = require("node:path");
const { chromium } = require("../../ui/node_modules/playwright");
const root = path.resolve(__dirname, "../.."),
  assets = process.env.STATIC_DIR || path.join(root, "static");
const out = process.env.RECEIPTS || "/tmp/routerkvm-security-ux";
const before = process.argv.includes("--before");
const origin = "https://security.test",
  token = {
    id: "fixture",
    name: "Lab observer",
    role: "view",
    client: "api",
    lastUsedAt: null,
    expiresAt: null,
  };
(async () => {
  fs.mkdirSync(out, { recursive: true });
  const browser = await chromium.launch({
    executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  });
  try {
    for (const width of [1280, 390]) {
      const context = await browser.newContext({
        reducedMotion: "reduce",
        viewport: { width, height: 844 },
        isMobile: width === 390,
      });
      await context.routeWebSocket("**/*", (ws) => ws.close());
      const p = await context.newPage();
      let writes = 0,
        policy,
        factor = false;
      const good = {
        getApiAccess: { enabled: true, tokens: [token] },
        getSecondFactor: { enabled: false },
        getCommandAudit: [
          {
            seq: 1,
            at: "2026-01-01T10:00:00Z",
            actor: "console",
            source: "console",
            slot: "default",
            operation: "login",
            status: "ok",
          },
        ],
        getAgentInputPaused: false,
      };
      await context.route("**/*", async (r) => {
        const u = new URL(r.request().url()),
          q = u.pathname;
        if (u.origin !== origin) return r.abort();
        if (q.startsWith("/static/")) {
          const f = path.join(assets, q.slice(8));
          return fs.existsSync(f) ? r.fulfill({ path: f }) : r.abort();
        }
        if (q.startsWith("/settings")) return r.fulfill({ path: path.join(assets, "index.html") });
        if (q === "/flint/rpc") {
          const { method, params } = r.request().postDataJSON();
          let result = good[method] ?? null;
          if (method === "setApiTokenPolicy") {
            if (params.password !== "fixture-only")
              return r.fulfill({
                json: { jsonrpc: "2.0", id: 1, error: { message: "Password confirmation failed" } },
              });
            policy = params;
            writes++;
            result = true;
          }
          if (method === "beginSecondFactor")
            result = { secret: "SYNTHETICKEY", qrPath: "M0 0h8v8H0Z" };
          if (method === "confirmSecondFactor") {
            factor = true;
            result = { recoveryCodes: ["fixture-code"] };
          }
          if (method === "getSecondFactor") result = { enabled: factor };
          return r.fulfill({ json: { jsonrpc: "2.0", id: 1, result } });
        }
        if (q === "/device" || q === "/device/status")
          return r.fulfill({ json: { isSetup: true, authMode: "password", deviceId: "fixture" } });
        if (q === "/routerkvm/targets")
          return r.fulfill({
            json: {
              profiles: [
                {
                  id: "default",
                  name: "Lab host",
                  monitors: [{ id: "primary", name: "Fixture HDMI" }],
                },
                { id: "bench", name: "Bench", monitors: [] },
              ],
            },
          });
        return r.fulfill({ json: { capabilities: [], name: "Local device", onboarding: false } });
      });
      p.on("pageerror", (e) => {
        throw e;
      });
      await p.goto(origin + "/settings/access/agents");
      await p.getByText("Lab observer", { exact: true }).first().waitFor();
      if (before) {
        await p.getByText("Existing token permissions").click();
        await p
          .locator("select")
          .filter({ has: p.locator("option[value=fixture]") })
          .selectOption("fixture");
      } else {
        await p.getByRole("button", { name: "Edit permissions for Lab observer" }).click();
        await p.getByLabel("Current password", { exact: true }).fill("incorrect");
        await p.getByRole("button", { name: "Save permissions" }).click();
        await p.getByText("Password confirmation failed").waitFor();
        if (writes !== 0) throw Error("Rejected permission change applied");
        await p.getByLabel("Current password", { exact: true }).fill("fixture-only");
      }
      await p.waitForTimeout(300);
      await p.screenshot({
        animations: "disabled",
        path: path.join(out, (before ? "before" : "after") + "-policy-" + width + ".png"),
      });
      if (!before) {
        await p.getByRole("button", { name: "Save permissions" }).click();
        await p.waitForTimeout(100);
        if (
          writes !== 1 ||
          policy.role !== "view" ||
          JSON.stringify(policy.slots) !== '["default"]' ||
          policy.scopes.includes("*")
        )
          throw Error("Policy changed unexpectedly");
        await p.getByRole("button", { name: "View activity" }).click();
        await p.getByText("login", { exact: true }).first().waitFor();
        await p.waitForTimeout(300);
        await p.screenshot({
          animations: "disabled",
          path: path.join(out, "after-events-" + width + ".png"),
        });
      }
      await p.goto(origin + "/settings/access");
      if (before) {
        await p.getByText(/Authenticator app \(TOTP\)/).click();
      } else {
        await p.getByRole("button", { name: "Set up authenticator" }).click();
        await p.getByLabel("Current password", { exact: true }).fill("fixture-only");
      }
      await p.waitForTimeout(300);
      await p.screenshot({
        animations: "disabled",
        path: path.join(out, (before ? "before" : "after") + "-factor-" + width + ".png"),
      });
      if (!before) {
        await p.getByRole("button", { name: "Continue", exact: true }).click();
        await p.getByLabel("Authenticator code", { exact: true }).fill("123456");
        await p.getByRole("button", { name: "Verify and enable" }).click();
        await p.getByText("fixture-code").waitFor();
      }
      await context.close();
      console.log(before ? "before" : "after", width, "passed");
    }
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
