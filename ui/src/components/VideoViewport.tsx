import { type PointerEvent as ReactPointerEvent, type RefObject, useRef, useState } from "react";

import { cx } from "@/cva.config";
import type { VideoViewportController } from "@hooks/useVideoViewport";
import {
  formatViewportZoom,
  overviewPreviewSize,
  visibleFrameRect,
} from "@hooks/videoViewport";

type Corner = "top-left" | "top-right" | "bottom-left" | "bottom-right";

const cornerClass: Record<Corner, string> = {
  "top-left": "left-2.5 top-2.5",
  "top-right": "right-2.5 top-2.5",
  "bottom-left": "left-2.5 bottom-2.5",
  "bottom-right": "right-2.5 bottom-2.5",
};

const clamp01 = (value: number) => Math.min(1, Math.max(0, value));

export default function VideoViewport({
  controller,
  containerRef,
}: {
  controller: VideoViewportController;
  containerRef: RefObject<HTMLDivElement | null>;
}) {
  const [corner, setCorner] = useState<Corner>("bottom-right");
  const [dragPosition, setDragPosition] = useState<{ left: number; top: number } | null>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const panelDrag = useRef<{
    pointerId: number;
    offsetX: number;
    offsetY: number;
    width: number;
    height: number;
    left: number;
    top: number;
  } | null>(null);
  const indicatorDrag = useRef<{
    pointerId: number;
    offsetX: number;
    offsetY: number;
  } | null>(null);

  const { geometry, ready, state } = controller;
  if (!ready || !geometry || state.zoom <= 1) return null;

  const previewSize = overviewPreviewSize(geometry.sourceWidth, geometry.sourceHeight);
  const visible = visibleFrameRect(state, geometry);
  const resetDisabled = state.zoom === 1;

  const handlePanelPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    if (e.target instanceof Element && e.target.closest("button")) return;
    const panel = panelRef.current;
    const container = containerRef.current;
    if (!panel || !container) return;
    e.preventDefault();
    e.stopPropagation();

    const panelRect = panel.getBoundingClientRect();
    const containerRect = container.getBoundingClientRect();
    const left = panelRect.left - containerRect.left;
    const top = panelRect.top - containerRect.top;
    panelDrag.current = {
      pointerId: e.pointerId,
      offsetX: e.clientX - panelRect.left,
      offsetY: e.clientY - panelRect.top,
      width: panelRect.width,
      height: panelRect.height,
      left,
      top,
    };
    try {
      e.currentTarget.setPointerCapture(e.pointerId);
    } catch {
      // Synthetic pointers may not be capturable.
    }
    setDragPosition({ left, top });
  };

  const handlePanelPointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = panelDrag.current;
    const container = containerRef.current;
    if (!drag || drag.pointerId !== e.pointerId || !container) return;
    e.preventDefault();
    e.stopPropagation();
    const containerRect = container.getBoundingClientRect();
    const maxLeft = Math.max(0, container.clientWidth - drag.width);
    const maxTop = Math.max(0, container.clientHeight - drag.height);
    const left = Math.min(maxLeft, Math.max(0, e.clientX - drag.offsetX - containerRect.left));
    const top = Math.min(maxTop, Math.max(0, e.clientY - drag.offsetY - containerRect.top));
    drag.left = left;
    drag.top = top;
    setDragPosition({ left, top });
  };

  const finishPanelDrag = (e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = panelDrag.current;
    const container = containerRef.current;
    if (!drag || drag.pointerId !== e.pointerId || !container) return;
    e.preventDefault();
    e.stopPropagation();
    panelDrag.current = null;
    const horizontal = drag.left + drag.width / 2 < container.clientWidth / 2 ? "left" : "right";
    const vertical = drag.top + drag.height / 2 < container.clientHeight / 2 ? "top" : "bottom";
    setCorner(`${vertical}-${horizontal}` as Corner);
    setDragPosition(null);
    try {
      if (e.currentTarget.hasPointerCapture(e.pointerId)) {
        e.currentTarget.releasePointerCapture(e.pointerId);
      }
    } catch {
      // The pointer may already be gone.
    }
  };

  const framePoint = (element: HTMLElement, clientX: number, clientY: number) => {
    const box = element.getBoundingClientRect();
    if (box.width <= 0 || box.height <= 0) return null;
    return {
      x: clamp01((clientX - box.left) / box.width),
      y: clamp01((clientY - box.top) / box.height),
    };
  };

  const moveIndicator = (element: HTMLElement, clientX: number, clientY: number) => {
    const point = framePoint(element, clientX, clientY);
    const drag = indicatorDrag.current;
    if (!point || !drag) return;
    controller.centerOnFrame(
      clamp01(point.x - drag.offsetX),
      clamp01(point.y - drag.offsetY),
    );
  };

  const handleIndicatorPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const point = framePoint(e.currentTarget, e.clientX, e.clientY);
    if (!point) return;
    e.preventDefault();
    e.stopPropagation();
    const centerX = visible.x + visible.width / 2;
    const centerY = visible.y + visible.height / 2;
    const inside =
      point.x >= visible.x &&
      point.x <= visible.x + visible.width &&
      point.y >= visible.y &&
      point.y <= visible.y + visible.height;
    const offsetX = inside ? point.x - centerX : 0;
    const offsetY = inside ? point.y - centerY : 0;
    indicatorDrag.current = { pointerId: e.pointerId, offsetX, offsetY };
    try {
      e.currentTarget.setPointerCapture(e.pointerId);
    } catch {
      // Synthetic pointers may not be capturable.
    }
    controller.centerOnFrame(clamp01(point.x - offsetX), clamp01(point.y - offsetY));
  };

  const handleIndicatorPointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = indicatorDrag.current;
    if (!drag || drag.pointerId !== e.pointerId) return;
    e.preventDefault();
    e.stopPropagation();
    moveIndicator(e.currentTarget, e.clientX, e.clientY);
  };

  const finishIndicatorDrag = (e: ReactPointerEvent<HTMLDivElement>) => {
    const drag = indicatorDrag.current;
    if (!drag || drag.pointerId !== e.pointerId) return;
    e.preventDefault();
    e.stopPropagation();
    indicatorDrag.current = null;
    try {
      if (e.currentTarget.hasPointerCapture(e.pointerId)) {
        e.currentTarget.releasePointerCapture(e.pointerId);
      }
    } catch {
      // The pointer may already be gone.
    }
  };

  return (
    <div
      ref={panelRef}
      data-testid="video-viewport-overview"
      data-video-viewport-ui=""
      data-corner={dragPosition ? "free" : corner}
      data-zoom={state.zoom.toFixed(3)}
      className={cx(
        "absolute z-20 flex w-max touch-none flex-col gap-1 rounded-lg border border-white/20 bg-black/75 p-1.5 text-white shadow-xl backdrop-blur-sm select-none",
        !dragPosition && cornerClass[corner],
      )}
      style={dragPosition ? { left: dragPosition.left, top: dragPosition.top } : undefined}
    >
      <div
        data-testid="video-viewport-drag"
        className="flex cursor-grab touch-none items-center justify-between gap-2 px-0.5 active:cursor-grabbing"
        title="Drag overview to snap to a corner"
        onPointerDown={handlePanelPointerDown}
        onPointerMove={handlePanelPointerMove}
        onPointerUp={finishPanelDrag}
        onPointerCancel={finishPanelDrag}
      >
        <span className="text-[10px] font-medium tracking-wide text-white/75">Overview</span>
        <span
          data-testid="video-viewport-zoom"
          className="font-mono text-[11px] leading-none tabular-nums text-white"
        >
          {formatViewportZoom(state.zoom)}
        </span>
        <button
          type="button"
          data-testid="video-viewport-reset"
          aria-label="Reset viewport zoom"
          disabled={resetDisabled}
          onPointerDown={e => e.stopPropagation()}
          onClick={e => {
            e.stopPropagation();
            controller.reset();
          }}
          className="rounded bg-white/15 px-1.5 py-0.5 text-[10px] leading-none font-medium text-white transition-colors hover:bg-white/25 disabled:cursor-default disabled:opacity-40"
        >
          Reset
        </button>
      </div>
      <div
        data-testid="video-viewport-preview"
        className={cx(
          "relative touch-none overflow-hidden rounded-sm bg-black",
          state.zoom > 1 ? "cursor-grab active:cursor-grabbing" : "cursor-default",
        )}
        style={{ width: previewSize.width, height: previewSize.height }}
        onPointerDown={handleIndicatorPointerDown}
        onPointerMove={handleIndicatorPointerMove}
        onPointerUp={finishIndicatorDrag}
        onPointerCancel={finishIndicatorDrag}
      >
        <canvas
          ref={controller.previewRef}
          data-testid="video-viewport-preview-canvas"
          aria-hidden="true"
          className="block h-full w-full"
        />
        {visible.width > 0 && visible.height > 0 && (
          <div
            data-testid="video-viewport-indicator"
            data-rect={[
              visible.x.toFixed(4),
              visible.y.toFixed(4),
              visible.width.toFixed(4),
              visible.height.toFixed(4),
            ].join(",")}
            className="pointer-events-none absolute border border-white bg-white/20 shadow-[0_0_0_1px_rgba(0,0,0,0.55)]"
            style={{
              left: `${visible.x * 100}%`,
              top: `${visible.y * 100}%`,
              width: `${visible.width * 100}%`,
              height: `${visible.height * 100}%`,
            }}
          />
        )}
      </div>
    </div>
  );
}
