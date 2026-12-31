import { type RefObject, useCallback, useEffect, useRef, useState } from "react";

import {
  type Size,
  type VideoViewportGeometry,
  type ViewportState,
  IDENTITY_VIEWPORT,
  centerViewportOnFrame,
  clampViewport,
  createViewportGeometry,
  overviewPreviewSize,
  panViewport,
  sameGeometry,
  sameViewport,
  mapClientPointToFrame,
  wheelZoomFactor,
  zoomViewportAt,
} from "./videoViewport";

export interface VideoViewportController {
  state: ViewportState;
  geometry: VideoViewportGeometry | null;
  ready: boolean;
  previewRef: RefObject<HTMLCanvasElement | null>;
  reset: () => void;
  getState: () => ViewportState;
  measureGeometry: () => VideoViewportGeometry | null;
  setViewport: (next: ViewportState) => void;
  centerOnFrame: (x: number, y: number) => void;
}

interface VideoViewportOptions {
  containerRef: RefObject<HTMLDivElement | null>;
  videoRef: RefObject<HTMLVideoElement | null>;
  active: boolean;
  routerKVM: boolean;
  manualControl: boolean;
}

const nonViewportTargetSelector = [
  "[data-video-viewport-ui]",
  "input",
  "textarea",
  "select",
  "button",
  "a[href]",
  '[contenteditable="true"]',
  '[role="dialog"]',
  '[role="alertdialog"]',
  '[role="menu"]',
  '[role="listbox"]',
  '[role="menuitem"]',
  '[role="option"]',
  '[role="tab"]',
  '[role="switch"]',
  '[role="checkbox"]',
  '[role="button"]',
].join(",");

function isNonViewportTarget(target: EventTarget | null) {
  return target instanceof Element && !!target.closest(nonViewportTargetSelector);
}

function frameSize(media: HTMLElement | null): Size | null {
  if (!media) return null;
  if (media instanceof HTMLCanvasElement) {
    return media.width > 0 && media.height > 0
      ? { width: media.width, height: media.height }
      : null;
  }
  if (media instanceof HTMLImageElement) {
    return media.complete && media.naturalWidth > 0 && media.naturalHeight > 0
      ? { width: media.naturalWidth, height: media.naturalHeight }
      : null;
  }
  if (media instanceof HTMLVideoElement) {
    return media.videoWidth > 0 && media.videoHeight > 0
      ? { width: media.videoWidth, height: media.videoHeight }
      : null;
  }
  return null;
}

function measureMediaGeometry(
  container: HTMLElement,
  media: HTMLElement,
  frame: Size,
): VideoViewportGeometry | null {
  const containerWidth = container.clientWidth;
  const containerHeight = container.clientHeight;
  const mediaWidth = media.clientWidth;
  const mediaHeight = media.clientHeight;
  if (!containerWidth || !containerHeight || !mediaWidth || !mediaHeight) return null;

  let mediaLeft: number;
  let mediaTop: number;
  if (media.offsetParent === container) {
    mediaLeft = media.offsetLeft;
    mediaTop = media.offsetTop;
  } else {
    mediaLeft = (containerWidth - mediaWidth) / 2;
    mediaTop = (containerHeight - mediaHeight) / 2;
  }

  return createViewportGeometry({
    containerWidth,
    containerHeight,
    mediaLeft,
    mediaTop,
    mediaWidth,
    mediaHeight,
    frameWidth: frame.width,
    frameHeight: frame.height,
  });
}

function drawOverview(
  preview: HTMLCanvasElement | null,
  media: HTMLElement,
  frame: Size,
) {
  if (!preview) return;
  if (media instanceof HTMLVideoElement && media.readyState < 2) return;
  if (media instanceof HTMLImageElement && !media.complete) return;
  const size = overviewPreviewSize(frame.width, frame.height);
  const dpr = Math.min(2, Math.max(1, window.devicePixelRatio || 1));
  const pixelWidth = Math.max(1, Math.round(size.width * dpr));
  const pixelHeight = Math.max(1, Math.round(size.height * dpr));
  if (preview.width !== pixelWidth || preview.height !== pixelHeight) {
    preview.width = pixelWidth;
    preview.height = pixelHeight;
  }
  const context = preview.getContext("2d", { alpha: false });
  if (!context) return;
  try {
    context.imageSmoothingEnabled = true;
    context.imageSmoothingQuality = "medium";
    context.drawImage(
      media as CanvasImageSource,
      0,
      0,
      frame.width,
      frame.height,
      0,
      0,
      preview.width,
      preview.height,
    );
  } catch {
    // A frame may be swapping underneath drawImage; the next rAF retries.
  }
}

export default function useVideoViewport({
  containerRef,
  videoRef,
  active,
  routerKVM,
  manualControl,
}: VideoViewportOptions): VideoViewportController {
  const [state, setState] = useState<ViewportState>({ ...IDENTITY_VIEWPORT });
  const [geometry, setGeometry] = useState<VideoViewportGeometry | null>(null);
  const [ready, setReady] = useState(false);
  const stateRef = useRef<ViewportState>(state);
  const geometryRef = useRef<VideoViewportGeometry | null>(null);
  const readyRef = useRef(false);
  const previewRef = useRef<HTMLCanvasElement | null>(null);

  const findMedia = useCallback((): HTMLElement | null => {
    const container = containerRef.current;
    if (!container) return null;
    if (routerKVM) return container.querySelector<HTMLElement>('[data-testid="flint-hdmi"]');
    return videoRef.current;
  }, [containerRef, routerKVM, videoRef]);

  const measure = useCallback((): VideoViewportGeometry | null => {
    const container = containerRef.current;
    if (!container) return null;
    const media = findMedia();
    const frame = frameSize(media);
    if (!media || !frame) return null;
    return measureMediaGeometry(container, media, frame);
  }, [containerRef, findMedia]);

  const commit = useCallback(
    (next: ViewportState, measured?: VideoViewportGeometry | null) => {
      const currentGeometry = measured ?? measure();
      const clamped = currentGeometry ? clampViewport(next, currentGeometry) : next;
      if (sameViewport(stateRef.current, clamped)) return;
      stateRef.current = clamped;
      setState(clamped);
    },
    [measure],
  );

  const reset = useCallback(() => {
    const next = { ...IDENTITY_VIEWPORT };
    stateRef.current = next;
    setState(next);
  }, []);

  const setViewport = useCallback(
    (next: ViewportState) => {
      commit(next);
    },
    [commit],
  );

  const centerOnFrame = useCallback(
    (x: number, y: number) => {
      const measured = measure();
      if (!measured) return;
      commit(centerViewportOnFrame(stateRef.current, measured, x, y), measured);
    },
    [commit, measure],
  );

  useEffect(() => {
    if (!active) {
      readyRef.current = false;
      geometryRef.current = null;
      setReady(false);
      setGeometry(null);
      return;
    }

    let frameRequest = 0;
    let lastDraw = -Infinity;
    const frameInterval = 1000 / 30;

    const tick = (time: number) => {
      frameRequest = requestAnimationFrame(tick);
      const container = containerRef.current;
      const media = findMedia();
      const frame = frameSize(media);
      if (!container || !media || !frame) {
        if (readyRef.current) {
          readyRef.current = false;
          setReady(false);
        }
        return;
      }
      const measured = measureMediaGeometry(container, media, frame);
      if (!measured) return;

      if (!sameGeometry(measured, geometryRef.current)) {
        geometryRef.current = measured;
        setGeometry(measured);
        commit(stateRef.current, measured);
      }

      if (!readyRef.current) {
        readyRef.current = true;
        setReady(true);
        lastDraw = -Infinity;
      }

      if (time - lastDraw >= frameInterval - 0.5) {
        drawOverview(previewRef.current, media, frame);
        lastDraw = time;
      }
    };

    frameRequest = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(frameRequest);
  }, [active, commit, containerRef, findMedia]);

  useEffect(() => {
    const container = containerRef.current;
    if (!container || !active) return;

    const handleWheel = (e: WheelEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
      if (!e.deltaY || isNonViewportTarget(e.target)) return;
      const measured = measure();
      if (!measured) return;
      const media = findMedia();
      if (!media) return;
      const mapped = mapClientPointToFrame(
        { x: e.clientX, y: e.clientY },
        media.getBoundingClientRect(),
        { width: measured.sourceWidth, height: measured.sourceHeight },
      );
      if (!mapped || mapped.outside) return;

      const box = container.getBoundingClientRect();
      const point = { x: e.clientX - box.left, y: e.clientY - box.top };
      const current = clampViewport(stateRef.current, measured);
      const factor = wheelZoomFactor(e.deltaY, e.deltaMode, measured.containerHeight);
      const next = zoomViewportAt(current, point, current.zoom * factor, measured);
      e.preventDefault();
      e.stopPropagation();
      commit(next, measured);
    };

    container.addEventListener("wheel", handleWheel, { capture: true, passive: false });
    return () => container.removeEventListener("wheel", handleWheel, true);
  }, [active, commit, containerRef, findMedia, measure]);

  useEffect(() => {
    const container = containerRef.current;
    if (!container || !active) return;

    let drag: { pointerId: number; lastX: number; lastY: number } | null = null;

    const handlePointerDown = (e: PointerEvent) => {
      if (e.button !== 0 || !e.isPrimary || e.pointerType === "touch") return;
      if (isNonViewportTarget(e.target)) return;
      const measured = measure();
      if (!measured) return;
      const current = clampViewport(stateRef.current, measured);
      if (current.zoom <= 1) return;

      const allowPan = e.altKey
        ? true
        : routerKVM &&
          !manualControl &&
          e.target === findMedia() &&
          !(e.target instanceof Element &&
            e.target.closest(
              'input,textarea,select,button,a[href],[contenteditable="true"],[role="dialog"],[role="menu"],[role="listbox"]',
            ));
      if (!allowPan) return;

      e.preventDefault();
      e.stopPropagation();
      drag = { pointerId: e.pointerId, lastX: e.clientX, lastY: e.clientY };
      try {
        container.setPointerCapture(e.pointerId);
      } catch {
        // Synthetic events may not have an active pointer to capture.
      }
    };

    const handlePointerMove = (e: PointerEvent) => {
      if (!drag || e.pointerId !== drag.pointerId) return;
      e.preventDefault();
      e.stopPropagation();
      const dx = e.clientX - drag.lastX;
      const dy = e.clientY - drag.lastY;
      drag.lastX = e.clientX;
      drag.lastY = e.clientY;
      const measured = measure();
      if (!measured) return;
      commit(panViewport(stateRef.current, dx, dy, measured), measured);
    };

    const endDrag = (e: PointerEvent) => {
      if (!drag || e.pointerId !== drag.pointerId) return;
      e.preventDefault();
      e.stopPropagation();
      drag = null;
      try {
        if (container.hasPointerCapture(e.pointerId)) container.releasePointerCapture(e.pointerId);
      } catch {
        // The pointer may already be released.
      }
    };

    container.addEventListener("pointerdown", handlePointerDown, true);
    container.addEventListener("pointermove", handlePointerMove, true);
    container.addEventListener("pointerup", endDrag, true);
    container.addEventListener("pointercancel", endDrag, true);
    container.addEventListener("lostpointercapture", endDrag, true);
    return () => {
      container.removeEventListener("pointerdown", handlePointerDown, true);
      container.removeEventListener("pointermove", handlePointerMove, true);
      container.removeEventListener("pointerup", endDrag, true);
      container.removeEventListener("pointercancel", endDrag, true);
      container.removeEventListener("lostpointercapture", endDrag, true);
    };
  }, [active, commit, containerRef, findMedia, manualControl, measure, routerKVM]);

  return {
    state,
    geometry,
    ready,
    previewRef,
    reset,
    getState: () => stateRef.current,
    measureGeometry: measure,
    setViewport,
    centerOnFrame,
  };
}

