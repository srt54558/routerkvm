type DiagnosticsEvent = {
  at: string;
  method: string;
  category: string;
};

type DiagnosticsHTTP = {
  capacity: number;
  total: number;
  retained: number;
  dropped: number;
  by_method: Record<string, number>;
  by_category: Record<string, number>;
  events: DiagnosticsEvent[];
};

export type DiagnosticsReport = {
  schema: number;
  scope: string;
  generated_at: string;
  uptime_seconds: number;
  app: {
    version: string;
    revision: string;
    go_version: string;
  };
  memory: {
    heap_alloc_bytes: number;
    heap_inuse_bytes: number;
    heap_idle_bytes: number;
    heap_objects: number;
    stack_inuse_bytes: number;
    sys_bytes: number;
    total_alloc_bytes: number;
    memory_limit_bytes: number;
    num_gc: number;
    gc_pause_total_ms: number;
    goroutines: number;
  };
  capture: {
    state: string;
    viewers: number;
    max_viewers: number;
    frames: number;
    bytes: number;
    last_frame_age_ms: number;
  };
  viewers: {
    leases: number;
    pending: number;
    active: number;
  };
  http: DiagnosticsHTTP;
  mqtt: {
    enabled: boolean;
    connected: boolean;
  };
};

const allowedMethods = new Set([
  "GET",
  "HEAD",
  "POST",
  "PUT",
  "PATCH",
  "DELETE",
  "OPTIONS",
  "OTHER",
]);
const allowedCategories = new Set([
  "other",
  "page",
  "auth",
  "device",
  "platform",
  "rpc",
  "status",
  "video",
  "diagnostics",
  "metrics",
  "static",
  "api",
]);
const allowedCaptureStates = new Set([
  "idle",
  "connecting",
  "streaming",
  "waiting-for-signal",
  "capture-offline",
  "capture-unplugged",
  "device-busy",
  "capture-error",
  "mode-rejected",
  "unknown",
]);

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

const finiteNumber = (value: unknown, fallback = 0) =>
  typeof value === "number" && Number.isFinite(value) ? value : fallback;

const nonNegative = (value: unknown) => Math.max(0, finiteNumber(value));

const boundedText = (value: unknown, fallback = "") =>
  typeof value === "string" ? value.slice(0, 200) : fallback;

const parseCounts = (value: unknown, allowed: Set<string>): Record<string, number> => {
  const out: Record<string, number> = {};
  if (!isRecord(value)) return out;
  let count = 0;
  for (const [key, raw] of Object.entries(value)) {
    if (count >= 64) break;
    if (!allowed.has(key)) continue;
    out[key] = nonNegative(raw);
    count++;
  }
  return out;
};

const parseEvents = (value: unknown): DiagnosticsEvent[] => {
  if (!Array.isArray(value)) return [];
  return value.slice(0, 256).map(item => {
    const record = isRecord(item) ? item : {};
    const method = boundedText(record.method, "OTHER");
    const category = boundedText(record.category, "other");
    return {
      at: boundedText(record.at),
      method: allowedMethods.has(method) ? method : "OTHER",
      category: allowedCategories.has(category) ? category : "other",
    };
  });
};

// parseReport rejects malformed payloads and selects only known fields. This
// keeps React rendering escaped and makes "Export JSON" safe: extra fields
// from a response can never be written into the exported file.
export const parseReport = (value: unknown): DiagnosticsReport => {
  if (
    !isRecord(value) ||
    typeof value.schema !== "number" ||
    typeof value.generated_at !== "string" ||
    !isRecord(value.app) ||
    !isRecord(value.memory) ||
    !isRecord(value.capture) ||
    !isRecord(value.viewers) ||
    !isRecord(value.http) ||
    !Array.isArray(value.http.events) ||
    !isRecord(value.mqtt)
  ) {
    throw new Error("Invalid diagnostics response");
  }
  const { app, memory, capture, viewers, http, mqtt } = value;
  const captureState = boundedText(capture.state, "unknown");
  const frameAge = finiteNumber(capture.last_frame_age_ms, -1);
  return {
    schema: finiteNumber(value.schema, 1),
    scope: boundedText(value.scope),
    generated_at: boundedText(value.generated_at),
    uptime_seconds: nonNegative(value.uptime_seconds),
    app: {
      version: boundedText(app.version),
      revision: boundedText(app.revision),
      go_version: boundedText(app.go_version),
    },
    memory: {
      heap_alloc_bytes: nonNegative(memory.heap_alloc_bytes),
      heap_inuse_bytes: nonNegative(memory.heap_inuse_bytes),
      heap_idle_bytes: nonNegative(memory.heap_idle_bytes),
      heap_objects: nonNegative(memory.heap_objects),
      stack_inuse_bytes: nonNegative(memory.stack_inuse_bytes),
      sys_bytes: nonNegative(memory.sys_bytes),
      total_alloc_bytes: nonNegative(memory.total_alloc_bytes),
      memory_limit_bytes: nonNegative(memory.memory_limit_bytes),
      num_gc: nonNegative(memory.num_gc),
      gc_pause_total_ms: nonNegative(memory.gc_pause_total_ms),
      goroutines: nonNegative(memory.goroutines),
    },
    capture: {
      state: allowedCaptureStates.has(captureState) ? captureState : "unknown",
      viewers: nonNegative(capture.viewers),
      max_viewers: nonNegative(capture.max_viewers),
      frames: nonNegative(capture.frames),
      bytes: nonNegative(capture.bytes),
      last_frame_age_ms: frameAge < 0 ? -1 : frameAge,
    },
    viewers: {
      leases: nonNegative(viewers.leases),
      pending: nonNegative(viewers.pending),
      active: nonNegative(viewers.active),
    },
    http: {
      capacity: nonNegative(http.capacity),
      total: nonNegative(http.total),
      retained: nonNegative(http.retained),
      dropped: nonNegative(http.dropped),
      by_method: parseCounts(http.by_method, allowedMethods),
      by_category: parseCounts(http.by_category, allowedCategories),
      events: parseEvents(http.events),
    },
    mqtt: {
      enabled: mqtt.enabled === true,
      connected: mqtt.connected === true,
    },
  };
};
