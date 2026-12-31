// One explicit human control lease in this tab. The browser never reconnects
// automatically and never resends ambiguous keystrokes or pointer transitions.
import { create } from "zustand";
export const useManualHID = create<{ state: "view" | "opening" | "control" | "unavailable" }>(
  () => ({ state: "view" }),
);
let socket: WebSocket | null = null;
let slot = "",
  monitor = "",
  timer = 0,
  lastACK = 0;
let ackQueue: Array<() => void> = [];
export function targetSlot() {
  return new URLSearchParams(location.search).get("slot") || "default";
}
function selectedMonitor() {
  return new URLSearchParams(location.search).get("monitor") || "primary";
}
export function stopHID(failed = false) {
  const old = socket;
  socket = null;
  window.clearInterval(timer);
  ackQueue = [];
  old?.close();
  useManualHID.setState({ state: failed ? "unavailable" : "view" });
}
function send(p: Uint8Array, ack = () => {}) {
  if (socket?.readyState !== WebSocket.OPEN) return false;
  if (
    targetSlot() !== slot ||
    selectedMonitor() !== monitor ||
    document.hidden ||
    ackQueue.length >= 8 ||
    socket.bufferedAmount > 128
  ) {
    stopHID(true);
    return false;
  }
  ackQueue.push(ack);
  socket.send(new Uint8Array(p));
  return true;
}
export function manualEpoch() {
  return socket?.readyState === WebSocket.OPEN ? socket : null;
}
export function manualAck(p: Uint8Array) {
  return new Promise<boolean>(resolve => {
    const t = window.setTimeout(() => resolve(false), 1000);
    if (
      !send(p, () => {
        clearTimeout(t);
        resolve(true);
      })
    ) {
      clearTimeout(t);
      resolve(false);
    }
  });
}
export function manualReport(p: Uint8Array) {
  return send(p);
}
export function startHID() {
  if (socket || document.hidden) return;
  slot = targetSlot();
  monitor = selectedMonitor();
  const ws = new WebSocket(
    "wss://" +
      location.host +
      "/routerkvm/hid/control?slot=" +
      encodeURIComponent(slot) +
      "&monitor=" +
      encodeURIComponent(monitor),
  );
  socket = ws;
  ws.binaryType = "arraybuffer";
  useManualHID.setState({ state: "opening" });
  const fail = () => {
    if (socket === ws) stopHID(true);
  };
  ws.onerror = fail;
  ws.onclose = fail;
  ws.onopen = () => {
    if (socket !== ws) return;
    lastACK = performance.now();
    useManualHID.setState({ state: "control" });
    timer = window.setInterval(() => {
      if (performance.now() - lastACK > 1200) fail();
      else if (!ackQueue.length) send(new Uint8Array(0));
    }, 300);
  };
  ws.onmessage = e => {
    if (socket !== ws) return;
    const ack = ackQueue.shift();
    if (
      !ack ||
      !(e.data instanceof ArrayBuffer) ||
      e.data.byteLength !== 1 ||
      new Uint8Array(e.data)[0] !== 0
    ) {
      fail();
      return;
    }
    lastACK = performance.now();
    ack();
  };
}
