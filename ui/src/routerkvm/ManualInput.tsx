import { useEffect, useRef, useState } from "react";
import { useLocation } from "react-router";

import { eventKeyCode, keys } from "@/keyboardMappings";
import AgentOverlay from "@components/AgentOverlay";
import {
  KeypressReportMessage,
  MouseReportMessage,
  PointerReportMessage,
  WheelReportMessage,
} from "@hooks/hidRpc";
import { useUiStore, useVideoStore } from "@hooks/stores";

import { cancelInputSequence } from "./hid-sequences";
import { useConsoleScope } from "./ConsoleScope";
import InputReview from "./InputReview";
import { manualReport, selectedBinding, stopHID, targetSlot, useManualHID } from "./manual-hid";
import { currentTarget } from "./target-selection";
import { useRouterKVMTransport } from "./transport";
// Mounted only in the video surface. Never captures keys from local textboxes.
export default function ManualInput() {
  const owner = useConsoleScope()?.principal?.role === "owner";
  const state = useManualHID(s => s.state),
    area = useRef<HTMLDivElement>(null),
    { search, pathname } = useLocation(),
    paired = useManualHID(s => s.binding === selectedBinding()),
    rel = useManualHID(s => s.relative || !s.absolute);
  const [fullscreen, setFullscreen] = useState(Boolean(document.fullscreenElement));
  useEffect(() => {
    const refresh = () => setFullscreen(Boolean(document.fullscreenElement));
    document.addEventListener("fullscreenchange", refresh);
    return () => document.removeEventListener("fullscreenchange", refresh);
  }, []);
  // Local menus and dialogs must never be click-through targets for the USB bridge.
  const localControlsOpen = useUiStore(s => s.disableVideoFocusTrap);
  useEffect(() => {
    if (localControlsOpen && state === "control") {
      manualReport(new Uint8Array([2, 0]));
      manualReport(new Uint8Array([6, 0, 0, 0]));
    }
  }, [localControlsOpen, state]);
  const live = useRouterKVMTransport(s => !s.paused && s.localFrame && s.status === "streaming");
  useEffect(() => {
    if (!live) stopHID();
  }, [live]);
  const width = useVideoStore(s => s.width),
    height = useVideoStore(s => s.height);
  useEffect(() => {
    const abort = new AbortController();
    const binding = selectedBinding();
    useManualHID.setState({ binding: null, absolute: false, relative: true });
    void fetch(
      "/routerkvm/hid/status?slot=" +
        encodeURIComponent(targetSlot()) +
        "&monitor=" +
        encodeURIComponent(currentTarget().monitor),
      {
        signal: abort.signal,
        cache: "no-store",
      },
    )
      .then(r => (r.ok ? r.json() : null))
      .then(x => {
        if (
          !abort.signal.aborted &&
          live &&
          pathname === "/" &&
          x?.paired &&
          selectedBinding() === binding
        ) {
          useManualHID.setState({
            binding,
            absolute: x.absolute === true,
            relative: x.absolute !== true,
          });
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
      useManualHID.setState({ binding: null, absolute: false, relative: true });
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
      {fullscreen && state === "control" && (
        <div className="pointer-events-none absolute inset-0 z-40">
          <AgentOverlay
            state="person"
            tokenName=""
            actionLabel="Release control"
            onResume={() => stopHID()}
            onTakeControl={() => {}}
          />
        </div>
      )}
      {owner && state !== "control" && currentTarget().monitor === "primary" && (
        <InputReview slot={targetSlot()} />
      )}
      {state === "control" && !localControlsOpen && (
        <div
          ref={area}
          tabIndex={0}
          role="application"
          aria-label="Manual KVM keyboard and pointer; Shift Escape releases control"
          className="absolute inset-0 z-[1] touch-none outline-none"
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
    </>
  );
}
