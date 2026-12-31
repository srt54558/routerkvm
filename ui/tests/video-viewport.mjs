import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

import { rolldown } from "rolldown";

const bundle = await rolldown({
  input: fileURLToPath(new URL("../src/hooks/videoViewport.ts", import.meta.url)),
});
const { output } = await bundle.generate({ format: "esm" });
await bundle.close();
const viewport = await import(
  `data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`
);
const {
  IDENTITY_VIEWPORT,
  MAX_VIEWPORT_ZOOM,
  centerViewportOnFrame,
  clampViewport,
  containRect,
  createViewportGeometry,
  formatViewportZoom,
  mapClientPointToFrame,
  mapPointToFrame,
  overviewPreviewSize,
  panViewport,
  sameGeometry,
  sameViewport,
  viewportTransformStyle,
  visibleFrameRect,
  wheelZoomFactor,
  zoomViewportAt,
  zoomViewportBy,
} = viewport;

const close = (a, b, message, epsilon = 1e-9) =>
  assert(Math.abs(a - b) <= epsilon, `${message ?? "value"}: ${a} !== ${b}`);
const closeRect = (actual, expected, message = "rect") => {
  for (const key of ["x", "y", "width", "height"]) {
    close(actual[key], expected[key], `${message}.${key}`, 1e-9);
  }
};

// object-contain geometry in a full container and a smaller centered element.
const full = createViewportGeometry({
  containerWidth: 800,
  containerHeight: 600,
  mediaLeft: 0,
  mediaTop: 0,
  mediaWidth: 800,
  mediaHeight: 600,
  frameWidth: 640,
  frameHeight: 360,
});
assert(full);
assert.deepEqual(containRect(640, 360, 800, 600), {
  left: 0,
  top: 75,
  width: 800,
  height: 450,
});
assert.deepEqual(containRect(640, 360, 400, 300), {
  left: 0,
  top: 37.5,
  width: 400,
  height: 225,
});
close(full.contentLeft, 0, "contentLeft");
close(full.contentTop, 75, "contentTop");
close(full.contentWidth, 800, "contentWidth");
close(full.contentHeight, 450, "contentHeight");
assert.equal(
  createViewportGeometry({
    containerWidth: 0,
    containerHeight: 600,
    mediaLeft: 0,
    mediaTop: 0,
    mediaWidth: 800,
    mediaHeight: 600,
    frameWidth: 640,
    frameHeight: 360,
  }),
  null,
);

const centered = createViewportGeometry({
  containerWidth: 800,
  containerHeight: 600,
  mediaLeft: 200,
  mediaTop: 150,
  mediaWidth: 400,
  mediaHeight: 300,
  frameWidth: 640,
  frameHeight: 360,
});
assert(centered);

// Identity has no CSS transform at all and reports the full frame.
assert.deepEqual(clampViewport({ zoom: 1, x: 0, y: 0 }, full), IDENTITY_VIEWPORT);
assert.deepEqual(clampViewport({ zoom: 0.5, x: 90, y: 90 }, full), { zoom: 1, x: 0, y: 0 });
assert.deepEqual(viewportTransformStyle({ zoom: 1, x: 0, y: 0 }), {});
const transformed = viewportTransformStyle({ zoom: 2, x: -40, y: 12.5 });
assert.equal(transformed.transform, "translate(-40px, 12.5px) scale(2)");
assert.equal(transformed.transformOrigin, "0 0");

// Wheel normalization and direction: negative deltaY zooms in, positive out.
assert.equal(wheelZoomFactor(0), 1);
assert(wheelZoomFactor(-100) > 1, "wheel up must zoom in");
assert(wheelZoomFactor(100) < 1, "wheel down must zoom out");
close(wheelZoomFactor(-100), 1 / wheelZoomFactor(100), "wheel factor is symmetric");
close(
  wheelZoomFactor(3, 1, 600),
  wheelZoomFactor(48, 0, 600),
  "deltaMode=line converts to pixels",
);
close(
  wheelZoomFactor(1, 2, 600),
  wheelZoomFactor(600, 0, 600),
  "deltaMode=page uses container height",
);

// Zoom is anchored at the cursor, clamped to the container and capped at 8x.
const atCenter = zoomViewportAt(IDENTITY_VIEWPORT, { x: 400, y: 300 }, 2, full);
assert.deepEqual(atCenter, { zoom: 2, x: -400, y: -300 });
const beforeLocal = (400 - full.mediaLeft - 0) / 1;
const afterLocal = (400 - full.mediaLeft - atCenter.x) / atCenter.zoom;
close(afterLocal, beforeLocal, "center anchor after zoom");
close((300 - full.mediaTop - atCenter.y) / atCenter.zoom, 300, "center Y anchor after zoom");

const offCenterPoint = { x: 100, y: 100 };
const offCenter = zoomViewportAt(IDENTITY_VIEWPORT, offCenterPoint, 4, full);
assert.deepEqual(offCenter, { zoom: 4, x: -300, y: -300 });
close((offCenterPoint.x - offCenter.x) / offCenter.zoom, 100, "off-center X anchor");
close((offCenterPoint.y - offCenter.y) / offCenter.zoom, 100, "off-center Y anchor");

assert.deepEqual(
  zoomViewportAt(IDENTITY_VIEWPORT, { x: 800, y: 600 }, 4, full),
  { zoom: 4, x: -2400, y: -1800 },
  "far corner anchors at the minimum translation",
);
assert.deepEqual(
  zoomViewportAt(IDENTITY_VIEWPORT, { x: 0, y: 0 }, 4, full),
  { zoom: 4, x: 0, y: 0 },
  "top-left anchors at the maximum translation",
);
assert.equal(
  zoomViewportAt(IDENTITY_VIEWPORT, { x: 400, y: 300 }, 99, full).zoom,
  MAX_VIEWPORT_ZOOM,
);
assert.equal(
  zoomViewportBy({ zoom: 7, x: -2800, y: -2100 }, { x: 400, y: 300 }, 4, full).zoom,
  MAX_VIEWPORT_ZOOM,
);
assert.deepEqual(
  zoomViewportAt({ zoom: 2, x: -400, y: -300 }, { x: 100, y: 100 }, 1, full),
  IDENTITY_VIEWPORT,
  "zooming out to 1x clears translation",
);
closeRect(visibleFrameRect(IDENTITY_VIEWPORT, full), { x: 0, y: 0, width: 1, height: 1 }, "1x visible");

// Centered smaller media stays centered when the scaled box still fills it.
const centeredAt2 = zoomViewportAt({ zoom: 1, x: 0, y: 0 }, { x: 400, y: 300 }, 2, centered);
assert.deepEqual(centeredAt2, { zoom: 2, x: -200, y: -150 });
closeRect(visibleFrameRect(centeredAt2, centered), { x: 0, y: 0, width: 1, height: 1 }, "centered 2x visible");

// Panning clamps to coverage; it cannot expose empty space around the media.
assert.deepEqual(panViewport({ zoom: 2, x: -400, y: -300 }, 1000, 1000, full), {
  zoom: 2,
  x: 0,
  y: 0,
});
assert.deepEqual(panViewport({ zoom: 2, x: -400, y: -300 }, -5000, -5000, full), {
  zoom: 2,
  x: -800,
  y: -600,
});
assert.deepEqual(panViewport(IDENTITY_VIEWPORT, 50, 50, full), IDENTITY_VIEWPORT);

// The overview indicator is in frame-normalized coordinates and accounts for
// object-contain letterboxing.
closeRect(
  visibleFrameRect(atCenter, full),
  { x: 0.25, y: 1 / 6, width: 0.5, height: 2 / 3 },
  "2x visible frame",
);
assert.deepEqual(
  centerViewportOnFrame(atCenter, full, 0.75, 0.5),
  { zoom: 2, x: -800, y: -300 },
);
assert.deepEqual(
  centerViewportOnFrame(atCenter, full, 0.25, 0.5),
  { zoom: 2, x: 0, y: -300 },
);
const centeredAtCorner = centerViewportOnFrame(atCenter, full, 0.8, 0.2);
assert.deepEqual(centeredAtCorner, { zoom: 2, x: -800, y: -30 });
// The requested frame point lands at the container center unless clamped.
const centeredAtMid = centerViewportOnFrame(atCenter, full, 0.5, 0.5);
close(
  (full.contentLeft + 0.5 * full.contentWidth) * centeredAtMid.zoom +
    centeredAtMid.x +
    full.mediaLeft,
  full.containerWidth / 2,
  "center point X",
);
close(
  (full.contentTop - full.mediaTop + 0.5 * full.contentHeight) * centeredAtMid.zoom +
    centeredAtMid.y +
    full.mediaTop,
  full.containerHeight / 2,
  "center point Y",
);
closeRect(visibleFrameRect(IDENTITY_VIEWPORT, full), { x: 0, y: 0, width: 1, height: 1 });
assert.equal(centeredAtCorner.zoom, 2);

// Preview sizing always preserves the source aspect ratio within the bounds.
assert.deepEqual(overviewPreviewSize(640, 360), { width: 160, height: 90 });
assert.deepEqual(overviewPreviewSize(960, 540), { width: 160, height: 90 });
assert.deepEqual(overviewPreviewSize(100, 200), { width: 48, height: 96 });
assert.deepEqual(overviewPreviewSize(0, 0), { width: 160, height: 90 });
assert.equal(formatViewportZoom(1), "1.0×");
assert.equal(formatViewportZoom(3.456), "3.5×");

// Absolute pointer mapping uses the transformed client box, object-contain fit,
// and optional picture crop. A transformed rect maps back to the same source
// coordinate as the untransformed rect.
const center = { width: 800, height: 600 };
assert.deepEqual(mapPointToFrame({ x: 400, y: 300 }, center, { width: 640, height: 360 }), {
  x: 0.5,
  y: 0.5,
  outside: false,
});
const inLetterbox = mapPointToFrame({ x: 400, y: 60 }, center, { width: 640, height: 360 });
assert.equal(inLetterbox?.outside, true);
assert.equal(inLetterbox?.y, 0);
const pictureCrop = mapPointToFrame(
  { x: 400, y: 300 },
  center,
  { width: 640, height: 360 },
  { x: 0.25, y: 0 },
);
assert.deepEqual(pictureCrop, { x: 0.5, y: 0.5, outside: false });
assert.equal(
  mapPointToFrame({ x: 100, y: 300 }, center, { width: 640, height: 360 }, { x: 0.25, y: 0 })
    ?.outside,
  true,
);
const transformedBox = { left: 100, top: 50, width: 1600, height: 1200 };
assert.deepEqual(
  mapClientPointToFrame({ x: 900, y: 650 }, transformedBox, { width: 640, height: 360 }),
  { x: 0.5, y: 0.5, outside: false },
);
assert.deepEqual(
  mapClientPointToFrame({ x: 500, y: 425 }, transformedBox, { width: 640, height: 360 }),
  { x: 0.25, y: 0.25, outside: false },
);

// Equality helpers are used by the live measurement loop to avoid render churn.
assert.equal(sameViewport(atCenter, { ...atCenter }), true);
assert.equal(sameViewport(atCenter, { ...atCenter, x: -401 }), false);
assert.equal(sameGeometry(full, { ...full }), true);
assert.equal(sameGeometry(full, { ...full, contentHeight: 449 }), false);
assert.equal(sameGeometry(full, null), false);
