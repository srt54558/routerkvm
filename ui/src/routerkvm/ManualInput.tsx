import { useEffect, useRef, useState } from "react";
import { useLocation } from "react-router";

import { eventKeyCode, keys } from "@/keyboardMappings";
import {
  KeypressReportMessage,
  MouseReportMessage,
  PointerReportMessage,
  WheelReportMessage,
} from "@hooks/hidRpc";
import { useVideoStore } from "@hooks/stores";

import { manualSecret, bootKey, cancelInputSequence } from "./hid-sequences";
import InputReview from "./InputReview";
import { manualReport, startHID, stopHID, targetSlot, useManualHID } from "./manual-hid";
import { useRouterKVMTransport } from "./transport";
// Mounted only in the video surface. Never captures keys from local textboxes.
export default function ManualInput() {
  const state = useManualHID(s => s.state),
    area = useRef<HTMLDivElement>(null),
    { search, pathname } = useLocation(),
    [paired, setPaired] = useState(false);
  const secret = useRef<HTMLInputElement>(null),
    [delay, setDelay] = useState(40),
    [boot, setBoot] = useState(59),
    [more, setMore] = useState(false),
    [feedback, setFeedback] = useState("");
  const live = useRouterKVMTransport(s => !s.paused && s.localFrame && s.status === "streaming"),
    [rel, setRel] = useState(false),
    [absolute, setAbsolute] = useState(false);
  useEffect(() => {
    if (!live) stopHID();
  }, [live]);
  const width = useVideoStore(s => s.width),
    height = useVideoStore(s => s.height);
  useEffect(() => {
    const abort = new AbortController();
    setPaired(false);
    void fetch(
      "/routerkvm/hid/status?slot=" +
        encodeURIComponent(targetSlot()) +
        "&monitor=" +
        encodeURIComponent(new URLSearchParams(search).get("monitor") || "primary"),
      {
        signal: abort.signal,
        cache: "no-store",
      },
    )
      .then(r => (r.ok ? r.json() : null))
      .then(x => {
        if (!abort.signal.aborted) {
          setPaired(x?.paired === true);
          setAbsolute(x?.absolute === true);
          if (!x?.absolute) setRel(true);
        }
      })
      .catch(() => {});
    const stop = () => stopHID(),
      hide = () => {
        if (document.hidden) stop();
      };
    window.addEventListener("blur", stop);
    window.addEventListener("pagehide", stop);
    document.addEventListener("visibilitychange", hide);
    return () => {
      abort.abort();
      stop();
      window.removeEventListener("blur", stop);
      window.removeEventListener("pagehide", stop);
      document.removeEventListener("visibilitychange", hide);
    };
  }, [search, pathname, live]);
  useEffect(() => {
    if (state === "control") area.current?.focus();
  }, [state]);
  const k = (e: React.KeyboardEvent, down: boolean) => {
    if (e.repeat) return;
    cancelInputSequence(false);
    e.preventDefault();
    e.stopPropagation();
    if (e.code === "Escape" && e.shiftKey) {
      stopHID();
      return;
    }
    const key = keys[eventKeyCode(e.nativeEvent)];
    if (key) manualReport(new KeypressReportMessage(key, down).marshal());
  };
  const last = useRef(0);
  const pointer = (e: React.PointerEvent<HTMLDivElement>, move = false) => {
    if (!width || !height) return;
    if (rel) {
      let dx = e.movementX,
        dy = e.movementY;
      if (move && !dx && !dy) return;
      if (e.type === "pointerdown") {
        e.currentTarget.focus();
        e.currentTarget.setPointerCapture(e.pointerId);
      }
      manualReport(
        new MouseReportMessage(
          Math.min(127, Math.max(-127, dx)),
          Math.min(127, Math.max(-127, dy)),
          e.buttons & 7,
        ).marshal(),
      );
      return;
    }
    const surface = e.currentTarget.parentElement?.querySelector('[data-testid="flint-hdmi"]');
    if (!surface) {
      stopHID();
      return;
    }
    const box = surface.getBoundingClientRect(),
      scale = Math.min(box.width / width, box.height / height),
      w = width * scale,
      h = height * scale;
    if (w <= 0 || h <= 0) return;
    const x = (e.clientX - box.left - (box.width - w) / 2) / w,
      y = (e.clientY - box.top - (box.height - h) / 2) / h;
    if (x < 0 || x > 1 || y < 0 || y > 1) {
      if (!move) stopHID();
      return;
    }
    if (move && performance.now() - last.current < 30) return;
    last.current = performance.now();
    if (e.type === "pointerdown") {
      e.currentTarget.focus();
      e.currentTarget.setPointerCapture(e.pointerId);
    }
    manualReport(
      new PointerReportMessage(
        Math.round(x * 32767),
        Math.round(y * 32767),
        e.buttons & 7,
      ).marshal(),
    );
  };
  if (!paired || !live || !width || !height || pathname !== "/") return null;
  return (
    <>
      {state !== "control" &&
        (!new URLSearchParams(search).get("monitor") ||
          new URLSearchParams(search).get("monitor") === "primary") && (
          <InputReview slot={targetSlot()} />
        )}{" "}
      {state === "control" && (
        <div
          ref={area}
          tabIndex={0}
          role="application"
          aria-label="Manual KVM keyboard and pointer; Shift Escape releases control"
          className="absolute inset-0 z-30 touch-none outline-none"
          onContextMenu={e => e.preventDefault()}
          onKeyDown={e => k(e, true)}
          onKeyUp={e => k(e, false)}
          onPointerDown={e => pointer(e)}
          onPointerUp={e => pointer(e)}
          onPointerMove={e => pointer(e, true)}
          onPointerCancel={() => stopHID()}
          onBlur={() => {
            manualReport(new Uint8Array([2, 0]));
            manualReport(new Uint8Array([6, 0, 0, 0]));
          }}
          onWheel={e => manualReport(new WheelReportMessage(-Math.sign(e.deltaY), 0).marshal())}
        />
      )}
      {state === "control" && (
        <div className="absolute right-2 bottom-2 z-40 rounded bg-black/90 p-1 text-xs text-white">
          <button type="button" onClick={() => setMore(!more)}>
            Input tools
          </button>
          {more && (
            <fieldset className="grid gap-1 p-1">
              <label>
                <input
                  type="checkbox"
                  disabled={!absolute}
                  checked={rel || !absolute}
                  onChange={e => setRel(e.target.checked)}
                />{" "}
                Relative pointer {!absolute && "(uncalibrated display layout)"}
              </label>
              <label>
                Preboot key{" "}
                <select aria-label="Boot key" value={boot} onChange={e => setBoot(+e.target.value)}>
                  <option value="59">F2</option>
                  <option value="69">F12</option>
                  <option value="76">Delete</option>
                </select>
              </label>
              <button
                onClick={() => {
                  setFeedback("Sending boot key");
                  void bootKey(boot).then(ok =>
                    setFeedback(ok ? "Sequence complete" : "Sequence stopped"),
                  );
                }}
              >
                Tap for 15 seconds
              </button>
              <label>
                Masked paste (US layout, no Enter)
                <input ref={secret} type="password" autoComplete="off" maxLength={128} />
              </label>
              <label>
                Inter-key delay (ms)
                <input
                  type="number"
                  min={10}
                  max={1000}
                  value={delay}
                  onChange={e => setDelay(+e.target.value)}
                />
              </label>
              <button
                onClick={() => {
                  const el = secret.current;
                  if (!el) return;
                  const value = el.value;
                  el.value = "";
                  setFeedback("Typing");
                  void manualSecret(value, delay).then(ok =>
                    setFeedback(ok ? "Finished" : "Stopped or unsupported text"),
                  );
                }}
              >
                Type into selected target
              </button>
              <button
                onClick={() => {
                  cancelInputSequence();
                  setFeedback("Cancelled");
                }}
              >
                Cancel sequence
              </button>
              <span role="status">{feedback}</span>
            </fieldset>
          )}
        </div>
      )}
      <button
        type="button"
        className="absolute top-2 right-2 z-40 rounded bg-black/80 px-2 py-1 text-xs text-white"
        onClick={() => (state === "view" || state === "unavailable" ? startHID() : stopHID())}
      >
        {state === "control"
          ? "Release control · Shift Esc"
          : state === "opening"
            ? "Cancel connection"
            : state === "unavailable"
              ? "Input unavailable · Retry"
              : "Take control"}
      </button>
    </>
  );
}
