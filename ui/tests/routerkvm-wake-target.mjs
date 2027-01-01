// Offline browser regression for RouterKVM target-aware ActionBar + Wake-on-LAN.
// Bundles the real component and uses a deterministic synthetic fetch fixture.
import assert from "node:assert/strict";
import { statSync } from "node:fs";
import { createServer } from "node:http";
import { fileURLToPath } from "node:url";

import { chromium } from "playwright";
import { rolldown } from "rolldown";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const entry = fileURLToPath(new URL("./routerkvm-wake-target-entry.ts", import.meta.url));
const aliases = {
  "@components/": "components/",
  "@hooks/": "hooks/",
  "@routes/": "routes/",
  "@/": "",
};
const mocks = {
  "@/routerkvm/TargetSettings": "\0targetSettings",
  "@/routerkvm/manual-hid": "\0manualHid",
  "@/routerkvm/InputToolsPopover": "\0emptyComponent",
  "@/routerkvm/AudioPreferences": "\0audioPrefs",
  "@components/popovers/ExtensionPopover": "\0emptyComponent",
  "@components/popovers/HostMediaPopover": "\0emptyComponent",
  "@components/popovers/MountPopover": "\0emptyComponent",
  "@components/popovers/PasteModal": "\0emptyComponent",
  "@hooks/stores": "\0stores",
  "@/hooks/stores": "\0stores",
  "@hooks/useAppNavigation": "\0navigation",
  "@hooks/useHostMedia": "\0hostMedia",
  "@hooks/usePhoneLayout": "\0phoneLayout",
  "@hooks/useJsonRpc": "\0jsonrpc",
  "@/hooks/useJsonRpc": "\0jsonrpc",
  "@localizations/messages.js": "\0messages",
  "@/notifications": "\0notifications",
  "react-hot-toast": "\0toast",
};

const messages = {
  action_bar_wake_on_lan: "Wake on LAN",
  action_bar_host_media: "Host media",
  action_bar_copy_text: "Copy text",
  action_bar_virtual_keyboard: "Virtual keyboard",
  action_bar_virtual_media: "Virtual media",
  action_bar_extension: "Extensions",
  action_bar_terminal: "Terminal",
  action_bar_computer_terminal: "Computer terminal",
  action_bar_connection_stats: "Connection stats",
  action_bar_settings: "Settings",
  action_bar_fullscreen: "Fullscreen",
  action_bar_more: "More",
  action_bar_group_keyboard: "Keyboard",
  action_bar_group_media: "Media",
  action_bar_group_power: "Power",
  kvm_terminal: "KVM terminal",
  paste_text: "Paste text",
  wake_on_lan: "Wake On LAN",
  wake_on_lan_description: "Send a Magic Packet to wake up a remote device.",
  wake_on_lan_device_list_wake: "Wake",
  wake_on_lan_device_list_add_new_device: "Add New Device",
  wake_on_lan_device_list_delete_device: "Delete device",
  wake_on_lan_magic_sent_success: "Magic Packet sent successfully",
  wake_on_lan_failed_send_magic: "Failed to send Magic Packet",
  wake_on_lan_invalid_mac: "Invalid MAC address",
  wake_on_lan_empty_no_devices_added: "No devices added",
  wake_on_lan_empty_add_device_to_start: "Add a device to start using Wake-on-LAN",
  wake_on_lan_empty_add_new_device: "Add New Device",
  wake_on_lan_add_device_device_name: "Device Name",
  wake_on_lan_add_device_mac_address: "MAC Address",
  wake_on_lan_add_device_broadcast_address: "Broadcast Address",
  wake_on_lan_add_device_broadcast_auto: "Auto",
  wake_on_lan_add_device_broadcast_custom: "Custom subnet",
  wake_on_lan_add_device_broadcast_ip: "Subnet Broadcast IP",
  wake_on_lan_add_device_save_device: "Save Device",
  wake_on_lan_failed_add_device: "Failed to add device",
  close: "Close",
  retry: "Retry",
  cancel: "Cancel",
  delete: "Delete",
};

async function buildBundle(viewOnly) {
  const env = viewOnly
    ? '{ "MODE": "device", "VITE_ROUTERKVM_VIEW_ONLY": "1" }'
    : '{ "MODE": "device" }';
  const bundle = await rolldown({
    input: entry,
    checks: { moduleLevelDirective: false },
    transform: {
      define: {
        "process.env.NODE_ENV": '"production"',
        "import.meta.env": env,
        "import.meta.hot": "undefined",
      },
    },
    plugins: [
      {
        name: "routerkvm-wake-test-env",
        resolveId(source) {
          if (source === entry) return entry;
          if (mocks[source]) return mocks[source];
          const prefix = Object.keys(aliases).find(alias => source.startsWith(alias));
          if (!prefix) return;
          const base = `${src}${aliases[prefix]}${source.slice(prefix.length)}`;
          return ["", ".tsx", ".ts", "/index.tsx", "/index.ts"]
            .map(ext => base + ext)
            .find(path => statSync(path, { throwIfNoEntry: false })?.isFile());
        },
        load(id) {
          if (id === "\0emptyComponent") return "export default function Empty() { return null; }";
          if (id === "\0targetSettings") return "export const TargetSwitcher = () => null;";
          if (id === "\0manualHid")
            return `
              export const selectedBinding = () => null;
              export const startHID = () => {};
              export const stopHID = () => {};
              export const useManualHID = selector => selector ? selector({ state: "view", binding: null }) : { state: "view", binding: null };
            `;
          if (id === "\0audioPrefs")
            return "export const useAudioPrefs = selector => selector ? selector({ enabled: false, gain: 0 }) : { enabled: false, gain: 0 };";
          if (id === "\0stores")
            return `
              const pick = (state, selector) => (selector ? selector(state) : state);
              const ui = { setDisableVideoFocusTrap() {}, terminalType: "none", setTerminalType() {}, connectionStatsOpen: false, setConnectionStatsOpen() {}, isOcrMode: false, setOcrMode() {}, pendingPasteText: null };
              const video = { width: 1280, height: 720, guestTerminal: false, setSize() {}, setClientSize() {} };
              const hid = { isVirtualKeyboardEnabled: false, setVirtualKeyboardEnabled() {} };
              export const AvailableTerminalTypes = {};
              export const useHidStore = selector => pick(hid, selector);
              export const useMountMediaStore = selector => pick({ remoteVirtualMediaState: null, camera: null, microphone: null }, selector);
              export const useCapability = name => window.__fixture?.capabilities?.[name] ?? name === "wake_on_lan";
              export const useSettingsStore = selector => pick({ developerMode: false }, selector);
              export const useUiStore = selector => pick(ui, selector);
              export const useVideoStore = selector => pick(video, selector);
              export const useRTCStore = selector => {
                const rtc = window.__rtc ?? { rpcDataChannel: { readyState: "closed" } };
                return pick(rtc, selector);
              };
            `;
          if (id === "\0navigation")
            return "export const useDeviceUiNavigation = () => ({ navigateTo: path => { (window.__navigations ||= []).push(path); } });";
          if (id === "\0hostMedia")
            return "export const useHostMediaStore = selector => selector ? selector({ camera: null, microphone: null, speakerSound: false }) : { camera: null, microphone: null, speakerSound: false };";
          if (id === "\0phoneLayout") return "export default () => false;";
          if (id === "\0jsonrpc")
            return `
              const send = (method, params, callback) => {
                (window.__jsonRpc ||= []).push({ method, params });
                if (window.__jsonRpcHandler) window.__jsonRpcHandler(method, params, callback);
              };
              export const useJsonRpc = () => ({ send });
            `;
          if (id === "\0messages") {
            return `const messages = ${JSON.stringify(messages)};
              export const m = new Proxy(messages, { get: (target, key) => () => target[key] ?? String(key) });`;
          }
          if (id === "\0notifications")
            return `
              const push = (type, message) => (window.__notifications ||= []).push({ type, message });
              export default { success: message => push("success", message), error: message => push("error", message) };
              export const Notifications = () => null;
            `;
          if (id === "\0toast")
            return "export default { error: message => (window.__toasts ||= []).push(message), success: message => (window.__toasts ||= []).push(message) };";
          if (id === entry)
            return `
              import { createElement } from "react";
              import { createRoot } from "react-dom/client";
              import { flushSync } from "react-dom";
              import { createBrowserRouter, RouterProvider } from "react-router";
              import ActionBar from "../src/components/ActionBar";
              import { ConsoleScope } from "../src/routerkvm/ConsoleScope";
              import { useRouterKVMTransport } from "../src/routerkvm/transport";
              let root = null;
              let router = null;
              window.mount = () => {
                root = createRoot(document.getElementById("root"));
                router = createBrowserRouter([
                  { path: "*", element: createElement(ConsoleScope.Provider,
                    {value:{principal:{role:window.__fixture.role || "owner",slot:"default",sessionId:"fixture"}}},
                    createElement(ActionBar, { requestFullscreen: async () => {} })) },
                ]);
                flushSync(() => root.render(createElement(RouterProvider, { router })));
              };
              window.unmount = () => {
                if (!root) return;
                flushSync(() => root.unmount());
                root = null;
                router = null;
              };
              window.go = url => router.navigate(url);
              window.setTransportStatus = status => {
                useRouterKVMTransport.setState({ status });
              };
            `;
        },
      },
    ],
  });
  const { output } = await bundle.generate({ format: "iife" });
  await bundle.close();
  return output[0].code;
}

const server = createServer((request, response) => {
  response.setHeader("Content-Type", "text/html; charset=utf-8");
  response.end('<!doctype html><html><body><div id="root"></div></body></html>');
});
await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
const origin = `http://127.0.0.1:${server.address().port}`;

const routerKVMBundle = await buildBundle(true);
const upstreamBundle = await buildBundle(false);
const browser = await chromium.launch({
  executablePath: process.env.CHROME_BIN,
  headless: true,
});
let activePage;

async function createPage(bundle, path, fixture) {
  // Each case owns a separate context. Release its renderer before the next case.
  await activePage?.close();
  const page = await browser.newPage({
    viewport: fixture.viewport ?? { width: 1280, height: 800 },
  });
  activePage = page;
  const errors = [];
  page.on("pageerror", error => {
    errors.push(error);
    console.error(error);
  });
  await page.goto(origin + path);
  await page.evaluate(initial => {
    const waitFor = (ms, signal, ignoreAbort, build) =>
      new Promise((resolve, reject) => {
        if (signal?.aborted && !ignoreAbort) {
          reject(new DOMException("Aborted", "AbortError"));
          return;
        }
        let settled = false;
        const abort = () => {
          if (ignoreAbort || settled) return;
          settled = true;
          clearTimeout(timer);
          reject(new DOMException("Aborted", "AbortError"));
        };
        const timer = setTimeout(
          () => {
            if (settled) return;
            settled = true;
            signal?.removeEventListener?.("abort", abort);
            try {
              resolve(build());
            } catch (error) {
              reject(error);
            }
          },
          Math.max(0, ms || 0),
        );
        signal?.addEventListener?.("abort", abort, { once: true });
      });
    if (initial.stripWidth) {
      Object.defineProperty(HTMLElement.prototype, "offsetWidth", { configurable: true, get() { return 100; } });
      Object.defineProperty(HTMLElement.prototype, "clientWidth", { configurable: true, get() { return initial.stripWidth; } });
    }
    const state = {
      role:initial.role ?? "owner",
      targets: initial.targets ?? { profiles: [] },
      presence: initial.presence ?? {},
      presenceDelay: initial.presenceDelay ?? {},
      presenceFail: initial.presenceFail ?? {},
      ignoreAbort: initial.ignoreAbort ?? false,
      capabilities: initial.capabilities ?? {},
      wake: initial.wake ?? {},
      requests: [],
      resolved: [],
    };
    // Tests can keep a specific slot's reply in flight until the intended
    // user interaction completes, independent of browser/process load.
    let release;
    const held = initial.holdPresence;
    const gate = new Promise(resolve => { release = resolve; });
    window.releasePresence = () => release();
    // A CI container with only loopback can report offline even though the
    // real local fixture is reachable. Model both parts of connectivity:
    // navigator.onLine AND the edge event, not an event with stale state.
    let connected = true;
    Object.defineProperty(navigator, "onLine", { get: () => connected });
    window.setFixtureOnline = online => {
      connected = online;
      window.dispatchEvent(new Event(online ? "online" : "offline"));
    };
    window.__fixture = state;
    window.__notifications = [];
    window.fetch = (input, init = {}) => {
      const raw = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      const url = new URL(raw, location.origin);
      const method = (init.method || "GET").toUpperCase();
      state.requests.push({
        method,
        path: url.pathname,
        target: url.searchParams.get("target"),
        url: url.pathname + url.search,
      });
      if (url.pathname === "/routerkvm/targets" && method === "GET") {
        return Promise.resolve(
          new Response(JSON.stringify(state.targets), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }
      if (url.pathname === "/routerkvm/integrations/presence" && method === "GET") {
        const slot = url.searchParams.get("target");
        const value = state.presence[slot] ?? { configured: true, state: "unknown" };
        const delay = state.presenceDelay[slot] ?? 0;
        const fail = !!state.presenceFail[slot];
        const ignoreAbort = !!state.ignoreAbort;
        return (slot === held ? gate : Promise.resolve()).then(() => waitFor(delay, init.signal, ignoreAbort, () => {
          state.resolved.push({ slot, value });
          if (fail) return Promise.reject(new TypeError("Failed to fetch"));
          if (value && typeof value === "object" && typeof value.__status === "number") {
            return new Response(value.body ?? "", { status: value.__status });
          }
          return new Response(JSON.stringify(value), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }));
      }
      if (url.pathname === "/routerkvm/integrations/wake" && method === "POST") {
        const slot = url.searchParams.get("target");
        const reply = state.wake[slot] ?? { status: 200, body: "" };
        if (reply.networkError) return Promise.reject(new TypeError("Failed to fetch"));
        return Promise.resolve(
          new Response(reply.body ?? "", {
            status: reply.status ?? 200,
            headers: { "Content-Type": "text/plain" },
          }),
        );
      }
      return Promise.reject(new Error(`Unexpected fixture request: ${method} ${raw}`));
    };
  }, fixture);
  await page.addScriptTag({ content: bundle });
  await page.evaluate(() => window.mount());
  return { page, errors };
}

async function waitForRequest(page, path, target) {
  await page.waitForFunction(
    ({ path, target }) =>
      window.__fixture.requests.some(
        request => request.path === path && (target === undefined || request.target === target),
      ),
    { path, target },
  );
}

async function openWakePopover(page) {
  await page.getByRole("button", { name: "Wake on LAN" }).click();
  const dialog = page.getByRole("dialog", { name: "Wake on LAN" });
  await dialog.waitFor();
  return dialog;
}

const targets = {
  profiles: [
    { id: "default", name: "Studio PC" },
    { id: "office", name: "Office PC" },
    { id: "lab", name: "Lab PC" },
  ],
};

try {
  // Console guests cannot trigger or even probe owner-only network presence.
  for (const role of ["view","control"]) {
    const {page,errors}=await createPage(routerKVMBundle,"/",{
      role,targets,presence:{default:{configured:true,state:"offline"}},stripWidth:1280
    });
    await page.getByRole("button",{name:"Settings"}).first().waitFor();
    assert.equal(await page.getByRole("button",{name:"Wake on LAN"}).count(),0);
    assert.ok(!(await page.evaluate(()=>window.__fixture.requests)).some(q=>q.path==="/routerkvm/integrations/presence"));
    assert.deepEqual(errors,[]);
  }
  // An online configured target has no Wake action in either layout.
  for (const width of [1280, 180]) {
    const { page, errors } = await createPage(routerKVMBundle, "/", {
      targets, presence: { default: { configured: true, state: "online" } }, stripWidth: width,
    });
    await page.waitForFunction(() => window.__fixture.resolved.some(entry => entry.slot === "default"));
    await page.waitForFunction(() => !document.querySelector('[aria-label="Wake on LAN"]'));
    assert.equal(await page.getByRole("button", { name: "Wake on LAN" }).count(), 0);
    const more = page.getByRole("button", { name: "More" });
    if (width === 180) assert.equal(await more.count(), 1, "narrow layout exercises overflow");
    if (await more.count()) {
      await more.click();
      assert.equal(await page.getByRole("menuitem", { name: "Wake on LAN" }).count(), 0);
    }
    assert.ok((await page.evaluate(() => window.__fixture.requests))
      .filter(request => request.path === "/routerkvm/integrations/presence")
      .every(request => request.target === "default"));
    assert.deepEqual(errors, []);
  }

  // A panel already open closes when the current target becomes online.
  {
    const { page, errors } = await createPage(routerKVMBundle, "/", {
      targets, presence: { default: { configured: true, state: "unknown" } },
    });
    const dialog = await openWakePopover(page);
    await dialog.getByText("Unknown", { exact: true }).waitFor();
    await page.evaluate(() => {
      window.__fixture.presence.default = { configured: true, state: "online" };
      window.dispatchEvent(new Event("online"));
    });
    await dialog.waitFor({ state: "hidden" });
    assert.equal(await page.getByRole("button", { name: "Wake on LAN" }).count(), 0);
    assert.deepEqual(errors, []);
  }

  // Configured unknown target: Unknown is not Offline, single wake POST, error shown.
  {
    const { page, errors } = await createPage(routerKVMBundle, "/", {
      targets,
      presence: { default: { configured: true, state: "unknown" } },
      wake: { default: { status: 409, body: "Target is online\n" } },
    });
    await waitForRequest(page, "/routerkvm/integrations/presence", "default");
    const dialog = await openWakePopover(page);
    await dialog.getByTestId("wake-target-name").getByText("Studio PC").waitFor();
    await dialog.getByText("Unknown", { exact: true }).waitFor();
    const text = await dialog.innerText();
    assert.equal(/offline/i.test(text), false, "unknown must not be labelled offline");
    const wake = dialog.getByRole("button", { name: "Wake", exact: true });
    assert.equal(await wake.count(), 1, "exactly one wake action for the current target");
    await wake.click();
    await dialog.getByText("Target is online", { exact: true }).waitFor();
    assert.deepEqual(
      await page.evaluate(() =>
        window.__fixture.requests
          .filter(
            request => request.method === "POST" || request.path === "/routerkvm/integrations/wake",
          )
          .map(request => ({ method: request.method, target: request.target })),
      ),
      [{ method: "POST", target: "default" }],
    );
    assert.equal(await page.getByRole("dialog").count(), 1, "error keeps the popover open");
    await page.evaluate(() => {
      window.__fixture.wake.default = { status: 200, body: "" };
    });
    await dialog.getByRole("button", { name: "Wake", exact: true }).click();
    await page.waitForFunction(() => document.querySelector('[role="dialog"]') === null);
    assert.deepEqual(await page.evaluate(() => window.__notifications), [
      { type: "success", message: "Magic Packet sent successfully" },
    ]);
    assert.deepEqual(errors, []);
  }

  // Unconfigured target: explain setup, never show Online or wake action.
  {
    const { page, errors } = await createPage(routerKVMBundle, "/", {
      targets,
      presence: { default: { configured: false, state: "online" } },
    });
    await waitForRequest(page, "/routerkvm/integrations/presence", "default");
    const dialog = await openWakePopover(page);
    await dialog.getByText("Not configured", { exact: true }).waitFor();
    assert.equal(await dialog.getByText("Online", { exact: true }).count(), 0);
    assert.equal(await dialog.getByRole("button", { name: /wake/i }).count(), 0);
    assert.match(await dialog.innerText(), /MAC/i);
    assert.deepEqual(
      await page.evaluate(() =>
        window.__fixture.requests.filter(request => request.method === "POST"),
      ),
      [],
    );
    assert.deepEqual(errors, []);
  }

  // An online previous slot must not hide Wake for a newly selected slot.
  {
    const { page, errors } = await createPage(routerKVMBundle, "/?slot=office", {
      targets,
      presence: {
        office: { configured: true, state: "online" },
        lab: { configured: true, state: "unknown" },
      },
      holdPresence: "lab",
    });
    await page.waitForFunction(() => window.__fixture.resolved.some(entry => entry.slot === "office"));
    await page.waitForFunction(() => !document.querySelector('[aria-label="Wake on LAN"]'));
    await page.evaluate(() => window.go("/?slot=lab"));
    await waitForRequest(page, "/routerkvm/integrations/presence", "lab");
    const dialog = await openWakePopover(page);
    await dialog.getByText("Checking presence…", { exact: true }).waitFor();
    assert.equal(await dialog.getByText("Online", { exact: true }).count(), 0);
    await dialog.getByTestId("wake-target-name").getByText("Lab PC").waitFor();
    await page.evaluate(() => window.releasePresence());
    await dialog.getByText("Unknown", { exact: true }).waitFor();
    assert.equal(await dialog.getByRole("button", { name: "Wake", exact: true }).count(), 1);
    assert.deepEqual(errors, []);
  }

  // In-flight response for the previous target cannot overwrite the current target.
  {
    const { page, errors } = await createPage(routerKVMBundle, "/?slot=office", {
      targets,
      ignoreAbort: true,
      presence: {
        office: { configured: true, state: "online" },
        lab: { configured: true, state: "unknown" },
      },
      holdPresence: "office",
    });
    await waitForRequest(page, "/routerkvm/integrations/presence", "office");
    const dialog = await openWakePopover(page);
    await page.evaluate(() => window.go("/?slot=lab"));
    await waitForRequest(page, "/routerkvm/integrations/presence", "lab");
    await dialog.getByTestId("wake-target-name").getByText("Lab PC").waitFor();
    await dialog.getByText("Unknown", { exact: true }).waitFor();
    await page.evaluate(() => window.releasePresence());
    await page.waitForFunction(() =>
      window.__fixture.resolved.some(entry => entry.slot === "office"),
    );
    await page.waitForTimeout(100);
    assert.equal(await dialog.getByText("Online", { exact: true }).count(), 0);
    assert.equal(await dialog.getByText("Office PC", { exact: true }).count(), 0);
    await dialog.getByText("Unknown", { exact: true }).waitFor();
    assert.deepEqual(errors, []);
  }

  // Disconnect makes Wake available; reconnect checks presence and hides it again.
  {
    const { page, errors } = await createPage(routerKVMBundle, "/", {
      targets, presence: { default: { configured: true, state: "online" } },
    });
    await page.waitForFunction(() => window.__fixture.resolved.some(entry => entry.slot === "default"));
    await page.waitForFunction(() => !document.querySelector('[aria-label="Wake on LAN"]'));
    await page.evaluate(() => window.setFixtureOnline(false));
    const dialog = await openWakePopover(page);
    await dialog.getByText("Connection lost. Presence will update when you reconnect.", { exact: true }).waitFor();
    await page.evaluate(() => window.setFixtureOnline(true));
    await dialog.waitFor({ state: "hidden" });
    assert.equal(await page.getByRole("button", { name: "Wake on LAN" }).count(), 0);
    await page.evaluate(() => {
      window.__fixture.presenceFail.default = true;
      window.setTransportStatus("streaming");
    });
    const failedDialog = await openWakePopover(page);
    await failedDialog.getByText("Presence is unavailable. Check the connection and try again.", { exact: true }).waitFor();
    await page.evaluate(() => {
      window.__fixture.presenceFail.default = false;
      window.__fixture.presence.default = { configured: true, state: "unknown" };
      window.setTransportStatus("connecting");
    });
    await failedDialog.getByText("Unknown", { exact: true }).waitFor();
    assert.equal(await failedDialog.getByRole("button", { name: "Wake", exact: true }).count(), 1);
    assert.deepEqual(errors, []);
  }

  // Upstream hardware profile keeps stored-device list and JSON-RPC wake path.
  {
    const { page, errors } = await createPage(upstreamBundle, "/", {
      targets,
      presence: { default: { configured: true, state: "online" } },
    });
    await page.evaluate(() => {
      window.__rtc = { rpcDataChannel: { readyState: "open" } };
      window.__wakeDevices = [{ name: "NAS", macAddress: "AA:BB:CC:DD:EE:FF" }];
      window.__jsonRpcHandler = (method, params, callback) => {
        if (!callback) return;
        if (method === "getWakeOnLanDevices") callback({ result: window.__wakeDevices });
        else if (method === "sendWOLMagicPacket") callback({ result: null });
        else if (method === "setWakeOnLanDevices") callback({ result: null });
      };
    });
    const dialog = await openWakePopover(page);
    await dialog.getByText("NAS", { exact: true }).waitFor();
    await dialog.getByText("aa:bb:cc:dd:ee:ff", { exact: true }).waitFor();
    await dialog.getByRole("button", { name: "Add New Device", exact: true }).waitFor();
    assert.equal(await dialog.getByTestId("wake-target-name").count(), 0);
    await dialog.getByRole("button", { name: "Wake", exact: true }).click();
    await page.waitForFunction(() => document.querySelector('[role="dialog"]') === null);
    const calls = await page.evaluate(() => ({
      jsonRpc: window.__jsonRpc,
      requests: window.__fixture.requests,
      notifications: window.__notifications,
    }));
    assert.deepEqual(
      calls.jsonRpc.map(call => call.method),
      ["getWakeOnLanDevices", "sendWOLMagicPacket"],
    );
    assert.deepEqual(calls.jsonRpc[1].params, { macAddress: "AA:BB:CC:DD:EE:FF" });
    assert.deepEqual(calls.requests, [], "upstream flow makes no RouterKVM HTTP requests");
    assert.deepEqual(calls.notifications, [
      { type: "success", message: "Magic Packet sent successfully" },
    ]);
    assert.deepEqual(errors, []);
  }

  console.log(
    "RouterKVM target wake: implicit default, online, unknown, unconfigured, retarget, stale response, disconnect, upstream JSON-RPC: OK",
  );
} finally {
  await browser.close();
  server.close();
}
