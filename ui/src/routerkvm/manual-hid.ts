// One explicit human control lease in this tab. The browser never reconnects
// automatically and never resends ambiguous keystrokes or pointer transitions.
import { create } from "zustand";

import { currentTarget } from "./target-selection";
type HIDState = {
  state: "view" | "opening" | "control" | "unavailable";
  // A positive probe belongs only to one explicit target/monitor selection.
  binding: string | null;
  absolute: boolean;
  relative: boolean;
};
export function selectedBinding() {
  const { slot, monitor } = currentTarget();
  return JSON.stringify([slot, monitor]);
}
export const useManualHID = create<HIDState>(() => ({
  state: "view",
  binding: null,
  absolute: false,
  relative: true,
}));
let socket: WebSocket | null = null;
let slot = "",
  monitor = "",
  timer = 0,
  lastACK = 0;
let ackQueue: Array<() => void> = [];
export function targetSlot() {
  return currentTarget().slot;
}
function selectedMonitor() {
  return currentTarget().monitor;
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
  if (socket || document.hidden || useManualHID.getState().binding !== selectedBinding()) return;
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
