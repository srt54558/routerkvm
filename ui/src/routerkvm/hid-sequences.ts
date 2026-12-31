import { KeyboardReportMessage } from "@hooks/hidRpc";

import { manualAck, manualEpoch, manualReport } from "./manual-hid";
// Human-invoked, bounded finite controls only; nothing is persisted or queued on the server.
let generation = 0,
  running = false;
export function cancelInputSequence(release = true) {
  generation++;
  if (running || release) manualReport(new KeyboardReportMessage([], 0).marshal());
  running = false;
}
export async function playChords(
  steps: ReadonlyArray<{ keys: number[]; modifier: number; delay: number }>,
) {
  if (
    !steps.length ||
    steps.length > 256 ||
    steps.some(
      s => s.keys.length > 6 || !Number.isInteger(s.delay) || s.delay < 0 || s.delay > 2000,
    ) ||
    steps.reduce((n, s) => n + s.delay, 0) > 30000
  )
    return false;
  const seq = ++generation,
    conn = manualEpoch();
  if (!conn) return false;
  running = true;
  try {
    for (const s of steps) {
      if (seq !== generation || conn !== manualEpoch()) return false;
      if (!(await manualAck(new KeyboardReportMessage(s.keys, s.modifier).marshal()))) return false;
      await new Promise(resolve => setTimeout(resolve, s.delay));
    }
    return (
      seq === generation &&
      conn === manualEpoch() &&
      (await manualAck(new KeyboardReportMessage([], 0).marshal()))
    );
  } finally {
    if (seq === generation) {
      running = false;
      if (conn === manualEpoch()) manualReport(new KeyboardReportMessage([], 0).marshal());
    }
  }
}
const plain = "abcdefghijklmnopqrstuvwxyz1234567890 -=[]\\;'\x60,./",
  shifted = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*() _+{}|:"~<>?';
const codes = [
  ...Array.from({ length: 26 }, (_, i) => 4 + i),
  ...Array.from({ length: 10 }, (_, i) => 30 + i),
  44,
  45,
  46,
  47,
  48,
  49,
  51,
  52,
  53,
  54,
  55,
  56,
];
// US layout only; no control characters, clipboard reads, terminal launching or Enter.
export function manualSecret(text: string, delay: number) {
  if (!text.length || text.length > 128 || !Number.isInteger(delay) || delay < 10 || delay > 1000)
    return Promise.resolve(false);
  const steps = [];
  for (const c of text) {
    let i = plain.indexOf(c),
      mod = 0;
    if (i < 0) {
      i = shifted.indexOf(c);
      mod = 2;
    }
    if (i < 0) return Promise.resolve(false);
    steps.push({ keys: [codes[i]], modifier: mod, delay: 20 }, { keys: [], modifier: 0, delay });
  }
  return playChords(steps);
}
export function bootKey(key: number) {
  if (![59, 69, 76].includes(key)) return Promise.resolve(false);
  return playChords(
    Array.from({ length: 100 }, (_, i) => ({
      keys: i % 2 ? [] : [key],
      modifier: 0,
      delay: i % 2 ? 280 : 20,
    })),
  );
}
