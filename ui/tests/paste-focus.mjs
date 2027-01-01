import assert from "node:assert/strict";
import { createServer } from "node:http";
import { fileURLToPath } from "node:url";

import { chromium, firefox } from "playwright";
import { rolldown } from "rolldown";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const entry = "\0entry";
const bundle = await rolldown({
  input: entry,
  plugins: [
    {
      name: "paste-focus-env",
      resolveId(source) {
        if (source === entry) return entry;
        if (source.startsWith("@/")) return `${src}${source.slice(2)}.ts`;
      },
      load(id) {
        if (id !== entry) return;
        return `
          import { lendFocus } from "@/keyboardMappings";

          const field = document.getElementById("field");
          let giveBack = null;
          window.events = [];
          document.addEventListener("keydown", e => {
            if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.code === "KeyV") {
              if (!e.repeat) giveBack = lendFocus(field);
              return;
            }
            e.preventDefault();
          });
          document.addEventListener("keyup", e => {
            if (e.code !== "KeyV") return;
            giveBack?.();
            giveBack = null;
          });
          document.addEventListener("paste", e => {
            e.preventDefault();
            window.events.push(e.clipboardData.getData("text/plain"));
          });
        `;
      },
    },
  ],
});
const { output } = await bundle.generate({ format: "iife" });
await bundle.close();

const marker = "pasted from the browser";
const page = `<!doctype html>
<input id="seed">
<video id="video" tabindex="-1"></video>
<textarea id="field" tabindex="-1" aria-hidden="true"></textarea>`;

const server = createServer((_, response) => {
  response.setHeader("content-type", "text/html");
  response.end(page);
}).listen(0, "127.0.0.1");
await new Promise(resolve => server.once("listening", resolve));
const origin = `http://localhost:${server.address().port}`;

for (const type of [chromium, firefox]) {
  const browser = await type.launch({
    executablePath: type === chromium ? process.env.CHROME_BIN : undefined,
    headless: true,
  });
  try {
    const context = await browser.newContext();
    if (type === chromium)
      await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin });
    const tab = await context.newPage();
    tab.on("pageerror", error => console.error(error));
    await tab.goto(`${origin}/`);
    await tab.addScriptTag({ content: output[0].code });
    await tab.click("#seed");
    await tab.evaluate(text => navigator.clipboard.writeText(text), marker);

    for (const owner of ["body", "video"]) {
      await tab.evaluate(owner => {
        window.events = [];
        document.activeElement.blur();
        if (owner === "video") document.getElementById("video").focus();
      }, owner);
      if (process.platform === "darwin" && type === chromium) {
        // Chromium DevTools needs the AppKit editing command for Cmd+Shift+V.
        // Playwright maps Cmd+V to Paste, but not the plain-text variant.
        // Chromium still emits the real paste event (with its actual clipboard).
        const cdp = await context.newCDPSession(tab);
        const key = { code: "KeyV", key: "V", modifiers: 12, windowsVirtualKeyCode: 86 };
        await cdp.send("Input.dispatchKeyEvent", {
          type: "rawKeyDown", ...key, commands: ["PasteAndMatchStyle"],
        });
        await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", ...key });
        await cdp.detach();
      } else {
        await tab.keyboard.press("ControlOrMeta+Shift+KeyV");
      }
      const name = `${type.name()}, focus on the ${owner}`;
      assert.deepEqual(
        await tab.evaluate(() => window.events),
        [marker],
        `${name}: one paste event`,
      );
      assert.equal(
        await tab.evaluate(() => document.activeElement.id || document.activeElement.tagName),
        owner === "body" ? "BODY" : "video",
        `${name}: the focus returns`,
      );
      assert.equal(await tab.inputValue("#field"), "", `${name}: the field stays empty`);
    }
  } finally {
    await browser.close();
  }
}
server.close();
console.log("Paste focus: Ctrl+Shift+V fires paste in Chromium and Firefox: OK");
