export const MIN_VIEWPORT_ZOOM = 1;
export const MAX_VIEWPORT_ZOOM = 8;
export const VIEWPORT_WHEEL_SENSITIVITY = 0.0025;

export interface Point {
  x: number;
  y: number;
}

export interface Size {
  width: number;
  height: number;
}

export interface Rect {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface NormalizedRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface ViewportState {
  zoom: number;
  x: number;
  y: number;
}

export interface ViewportGeometryInput {
  containerWidth: number;
  containerHeight: number;
  mediaLeft: number;
  mediaTop: number;
  mediaWidth: number;
  mediaHeight: number;
  frameWidth: number;
  frameHeight: number;
}

export interface VideoViewportGeometry extends Size {
  containerWidth: number;
  containerHeight: number;
  mediaLeft: number;
  mediaTop: number;
  mediaWidth: number;
  mediaHeight: number;
  sourceWidth: number;
  sourceHeight: number;
  contentLeft: number;
  contentTop: number;
  contentWidth: number;
  contentHeight: number;
}

export interface FramePointer {
  x: number;
  y: number;
  outside: boolean;
}

export const IDENTITY_VIEWPORT: ViewportState = { zoom: 1, x: 0, y: 0 };

const clamp = (value: number, min: number, max: number) => {
  const result = Math.min(max, Math.max(min, value));
  return result === 0 ? 0 : result;
};

const finite = (...values: number[]) => values.every(Number.isFinite);

/**
 * Fits a source rectangle inside a box while preserving its aspect ratio.
 * Returned coordinates are relative to the box's top-left corner.
 */
export function containRect(
  sourceWidth: number,
  sourceHeight: number,
  boxWidth: number,
  boxHeight: number,
): Rect {
  if (!finite(sourceWidth, sourceHeight, boxWidth, boxHeight) || sourceWidth <= 0 || sourceHeight <= 0 || boxWidth <= 0 || boxHeight <= 0) {
    return { left: 0, top: 0, width: 0, height: 0 };
  }
  const scale = Math.min(boxWidth / sourceWidth, boxHeight / sourceHeight);
  const width = sourceWidth * scale;
  const height = sourceHeight * scale;
  return {
    left: (boxWidth - width) / 2,
    top: (boxHeight - height) / 2,
    width,
    height,
  };
}

export function createViewportGeometry(
  input: ViewportGeometryInput,
): VideoViewportGeometry | null {
  const {
    containerWidth,
    containerHeight,
    mediaLeft,
    mediaTop,
    mediaWidth,
    mediaHeight,
    frameWidth,
    frameHeight,
  } = input;
  if (
    !finite(
      containerWidth,
      containerHeight,
      mediaLeft,
      mediaTop,
      mediaWidth,
      mediaHeight,
      frameWidth,
      frameHeight,
    ) ||
    containerWidth <= 0 ||
    containerHeight <= 0 ||
    mediaWidth <= 0 ||
    mediaHeight <= 0 ||
    frameWidth <= 0 ||
    frameHeight <= 0
  ) {
    return null;
  }
  const fit = containRect(frameWidth, frameHeight, mediaWidth, mediaHeight);
  if (fit.width <= 0 || fit.height <= 0) return null;
  return {
    width: containerWidth,
    height: containerHeight,
    containerWidth,
    containerHeight,
    mediaLeft,
    mediaTop,
    mediaWidth,
    mediaHeight,
    sourceWidth: frameWidth,
    sourceHeight: frameHeight,
    contentLeft: mediaLeft + fit.left,
    contentTop: mediaTop + fit.top,
    contentWidth: fit.width,
    contentHeight: fit.height,
  };
}

export function sameViewport(a: ViewportState, b: ViewportState) {
  return a.zoom === b.zoom && a.x === b.x && a.y === b.y;
}

export function sameGeometry(a: VideoViewportGeometry | null, b: VideoViewportGeometry | null) {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.containerWidth === b.containerWidth &&
    a.containerHeight === b.containerHeight &&
    a.mediaLeft === b.mediaLeft &&
    a.mediaTop === b.mediaTop &&
    a.mediaWidth === b.mediaWidth &&
    a.mediaHeight === b.mediaHeight &&
    a.sourceWidth === b.sourceWidth &&
    a.sourceHeight === b.sourceHeight &&
    a.contentLeft === b.contentLeft &&
    a.contentTop === b.contentTop &&
    a.contentWidth === b.contentWidth &&
    a.contentHeight === b.contentHeight
  );
}

/**
 * Keeps the transformed media box covering the container when it is larger,
 * or centered in the container when it is smaller.
 */
export function clampViewport(
  state: ViewportState,
  geometry: VideoViewportGeometry,
): ViewportState {
  const zoom = clamp(
    Number.isFinite(state.zoom) ? state.zoom : 1,
    MIN_VIEWPORT_ZOOM,
    MAX_VIEWPORT_ZOOM,
  );
  if (zoom === MIN_VIEWPORT_ZOOM) return { ...IDENTITY_VIEWPORT };

  const clampAxis = (
    value: number,
    mediaOffset: number,
    mediaSize: number,
    containerSize: number,
  ) => {
    const scaled = mediaSize * zoom;
    if (scaled <= containerSize) {
      return (containerSize - scaled) / 2 - mediaOffset;
    }
    const min = containerSize - mediaOffset - scaled;
    const max = -mediaOffset;
    return clamp(value, min, max);
  };

  return {
    zoom,
    x: clampAxis(state.x, geometry.mediaLeft, geometry.mediaWidth, geometry.containerWidth),
    y: clampAxis(state.y, geometry.mediaTop, geometry.mediaHeight, geometry.containerHeight),
  };
}

/**
 * Zooms to an absolute factor while keeping the media point under `point`
 * (container coordinates) stationary on screen.
 */
export function zoomViewportAt(
  state: ViewportState,
  point: Point,
  nextZoom: number,
  geometry: VideoViewportGeometry,
): ViewportState {
  const zoom = clamp(
    Number.isFinite(nextZoom) ? nextZoom : state.zoom,
    MIN_VIEWPORT_ZOOM,
    MAX_VIEWPORT_ZOOM,
  );
  if (zoom === MIN_VIEWPORT_ZOOM) return { ...IDENTITY_VIEWPORT };
  const current = clampViewport(state, geometry);
  const localX = (point.x - geometry.mediaLeft - current.x) / current.zoom;
  const localY = (point.y - geometry.mediaTop - current.y) / current.zoom;
  return clampViewport(
    {
      zoom,
      x: point.x - geometry.mediaLeft - localX * zoom,
      y: point.y - geometry.mediaTop - localY * zoom,
    },
    geometry,
  );
}

export function zoomViewportBy(
  state: ViewportState,
  point: Point,
  factor: number,
  geometry: VideoViewportGeometry,
): ViewportState {
  if (!Number.isFinite(factor) || factor <= 0) return clampViewport(state, geometry);
  return zoomViewportAt(state, point, state.zoom * factor, geometry);
}

export function panViewport(
  state: ViewportState,
  dx: number,
  dy: number,
  geometry: VideoViewportGeometry,
): ViewportState {
  const current = clampViewport(state, geometry);
  if (current.zoom === MIN_VIEWPORT_ZOOM) return current;
  return clampViewport(
    {
      zoom: current.zoom,
      x: current.x + (Number.isFinite(dx) ? dx : 0),
      y: current.y + (Number.isFinite(dy) ? dy : 0),
    },
    geometry,
  );
}

export function normalizeWheelDelta(delta: number, deltaMode = 0, pageSize = 800) {
  if (!Number.isFinite(delta)) return 0;
  if (deltaMode === 1) return delta * 16;
  if (deltaMode === 2) return delta * (pageSize > 0 ? pageSize : 800);
  return delta;
}

export function wheelZoomFactor(deltaY: number, deltaMode = 0, pageSize = 800) {
  const pixels = normalizeWheelDelta(deltaY, deltaMode, pageSize);
  if (!pixels) return 1;
  return Math.exp(-pixels * VIEWPORT_WHEEL_SENSITIVITY);
}

/**
 * Returns the normalized portion of the source frame currently visible in the
 * container. The result is always clipped to the frame bounds.
 */
export function visibleFrameRect(
  state: ViewportState,
  geometry: VideoViewportGeometry,
): NormalizedRect {
  const current = clampViewport(state, geometry);
  const frameLeft = geometry.contentLeft - geometry.mediaLeft;
  const frameTop = geometry.contentTop - geometry.mediaTop;
  const frameWidth = geometry.contentWidth;
  const frameHeight = geometry.contentHeight;

  const localLeft = (0 - geometry.mediaLeft - current.x) / current.zoom;
  const localTop = (0 - geometry.mediaTop - current.y) / current.zoom;
  const localRight = (geometry.containerWidth - geometry.mediaLeft - current.x) / current.zoom;
  const localBottom = (geometry.containerHeight - geometry.mediaTop - current.y) / current.zoom;

  const left = Math.max(localLeft, frameLeft);
  const top = Math.max(localTop, frameTop);
  const right = Math.min(localRight, frameLeft + frameWidth);
  const bottom = Math.min(localBottom, frameTop + frameHeight);
  if (right <= left || bottom <= top) return { x: 0, y: 0, width: 0, height: 0 };

  return {
    x: clamp((left - frameLeft) / frameWidth, 0, 1),
    y: clamp((top - frameTop) / frameHeight, 0, 1),
    width: clamp((right - left) / frameWidth, 0, 1),
    height: clamp((bottom - top) / frameHeight, 0, 1),
  };
}

/**
 * Moves the viewport so the normalized source-frame point is at the container
 * center. Used by dragging the overview indicator.
 */
export function centerViewportOnFrame(
  state: ViewportState,
  geometry: VideoViewportGeometry,
  normalizedX: number,
  normalizedY: number,
): ViewportState {
  const current = clampViewport(state, geometry);
  if (current.zoom === MIN_VIEWPORT_ZOOM) return current;
  const frameLeft = geometry.contentLeft - geometry.mediaLeft;
  const frameTop = geometry.contentTop - geometry.mediaTop;
  const localX = frameLeft + clamp(normalizedX, 0, 1) * geometry.contentWidth;
  const localY = frameTop + clamp(normalizedY, 0, 1) * geometry.contentHeight;
  return clampViewport(
    {
      zoom: current.zoom,
      x: geometry.containerWidth / 2 - geometry.mediaLeft - localX * current.zoom,
      y: geometry.containerHeight / 2 - geometry.mediaTop - localY * current.zoom,
    },
    geometry,
  );
}

export function viewportTransformStyle(state: ViewportState): {
  transform?: string;
  transformOrigin?: string;
} {
  if (state.zoom === MIN_VIEWPORT_ZOOM) return {};
  return {
    transform: `translate(${state.x}px, ${state.y}px) scale(${state.zoom})`,
    transformOrigin: "0 0",
  };
}

/**
 * Maps a point in an element-relative box to normalized frame coordinates,
 * accounting for object-contain letterboxing and the optional picture bitmap
 * crop (bars are normalized fractions of the source frame).
 */
export function mapPointToFrame(
  point: Point,
  box: Size,
  source: Size,
  bars: Point = { x: 0, y: 0 },
): FramePointer | null {
  if (
    !finite(point.x, point.y, box.width, box.height, source.width, source.height, bars.x, bars.y) ||
    box.width <= 0 ||
    box.height <= 0 ||
    source.width <= 0 ||
    source.height <= 0
  ) {
    return null;
  }
  const fit = containRect(source.width, source.height, box.width, box.height);
  const left = fit.left + fit.width * bars.x;
  const top = fit.top + fit.height * bars.y;
  const width = fit.width * (1 - 2 * bars.x);
  const height = fit.height * (1 - 2 * bars.y);
  if (width <= 0 || height <= 0) return null;
  const relativeX = point.x - left;
  const relativeY = point.y - top;
  const outside =
    relativeX < 0 || relativeX > width || relativeY < 0 || relativeY > height;
  return {
    x: clamp(relativeX / width, 0, 1),
    y: clamp(relativeY / height, 0, 1),
    outside,
  };
}

export function mapClientPointToFrame(
  client: Point,
  box: Rect,
  source: Size,
  bars: Point = { x: 0, y: 0 },
): FramePointer | null {
  if (!finite(box.left, box.top, box.width, box.height)) return null;
  return mapPointToFrame(
    { x: client.x - box.left, y: client.y - box.top },
    { width: box.width, height: box.height },
    source,
    bars,
  );
}

export function overviewPreviewSize(
  frameWidth: number,
  frameHeight: number,
  maxWidth = 160,
  maxHeight = 96,
): Size {
  if (
    !finite(frameWidth, frameHeight, maxWidth, maxHeight) ||
    frameWidth <= 0 ||
    frameHeight <= 0 ||
    maxWidth <= 0 ||
    maxHeight <= 0
  ) {
    return { width: 160, height: 90 };
  }
  const scale = Math.min(maxWidth / frameWidth, maxHeight / frameHeight);
  return {
    width: Math.max(1, Math.round(frameWidth * scale)),
    height: Math.max(1, Math.round(frameHeight * scale)),
  };
}

export function formatViewportZoom(zoom: number) {
  return `${zoom.toFixed(1)}×`;
}
