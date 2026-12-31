import { useEffect, useRef, useState, type ReactNode } from "react";

// Self-contained app-only diagnostics panel. It consumes the redacted
// /flint/diagnostics snapshot, polls with cleanup, and exports only a
// re-validated, allowlisted copy of the snapshot as a local JSON file.

type BadgeTone = "neutral" | "ok" | "warn" | "danger";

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

type DiagnosticsReport = {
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
const parseReport = (value: unknown): DiagnosticsReport => {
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

const formatDuration = (totalSeconds: number) => {
  let seconds = Math.max(0, Math.floor(finiteNumber(totalSeconds)));
  const days = Math.floor(seconds / 86400);
  seconds -= days * 86400;
  const hours = Math.floor(seconds / 3600);
  seconds -= hours * 3600;
  const minutes = Math.floor(seconds / 60);
  seconds -= minutes * 60;
  const parts: string[] = [];
  if (days > 0) parts.push(`${String(days)}d`);
  if (hours > 0) parts.push(`${String(hours)}h`);
  if (minutes > 0) parts.push(`${String(minutes)}m`);
  if (seconds > 0 || parts.length === 0) parts.push(`${String(seconds)}s`);
  return parts.join(" ");
};

const formatBytes = (bytes: number) => {
  const value = nonNegative(bytes);
  if (value === 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB"];
  const exponent = Math.min(units.length - 1, Math.floor(Math.log(value) / Math.log(1024)));
  const scaled = value / 1024 ** exponent;
  return `${exponent === 0 ? formatNumber(scaled) : scaled.toFixed(1)} ${units[exponent]}`;
};

const formatNumber = (value: number) => Math.round(nonNegative(value)).toLocaleString();

const formatTime = (value: string) => {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "–" : date.toLocaleTimeString();
};

const formatDateTime = (value: string) => {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "–" : date.toLocaleString();
};

const formatFrameAge = (ageMs: number) => {
  if (!Number.isFinite(ageMs) || ageMs < 0) return "No frame yet";
  if (ageMs >= 1000) return `${(ageMs / 1000).toFixed(1)} s`;
  return `${Math.round(ageMs)} ms`;
};

const formatPause = (pauseMs: number) => {
  if (!Number.isFinite(pauseMs) || pauseMs <= 0) return "0 ms";
  if (pauseMs >= 1000) return `${(pauseMs / 1000).toFixed(2)} s`;
  return `${pauseMs.toFixed(pauseMs < 10 ? 2 : 1)} ms`;
};

const toneClass: Record<BadgeTone, string> = {
  neutral: "bg-surface-strong text-ink-muted",
  ok: "bg-green-600/10 text-green-700 dark:bg-green-400/15 dark:text-green-300",
  warn: "bg-amber-500/15 text-amber-800 dark:bg-amber-400/15 dark:text-amber-200",
  danger: "bg-red-600/10 text-red-700 dark:bg-red-400/15 dark:text-red-300",
};

const buttonClass =
  "inline-flex h-8 shrink-0 cursor-pointer items-center justify-center rounded-lg bg-control px-3 text-[13px] font-medium text-ink shadow-xs ring-1 ring-line-strong ring-inset transition hover:bg-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent active:translate-y-px disabled:pointer-events-none disabled:opacity-50";
const primaryButtonClass =
  "inline-flex h-8 shrink-0 cursor-pointer items-center justify-center rounded-lg bg-accent px-3 text-[13px] font-medium text-white transition hover:brightness-110 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent active:translate-y-px disabled:pointer-events-none disabled:opacity-50";

function Badge({ tone, children }: { tone: BadgeTone; children: ReactNode }) {
  return (
    <span
      className={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] leading-none font-medium ${toneClass[tone]}`}
    >
      {children}
    </span>
  );
}

function DiagnosticsCard({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="rounded-xl bg-surface p-4">
      <h3 className="mb-3 text-[13px] leading-5 font-semibold text-ink">{title}</h3>
      <div className="space-y-2">{children}</div>
    </section>
  );
}

function DiagnosticsRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-4 text-[13px] leading-5">
      <span className="shrink-0 text-ink-muted">{label}</span>
      <span className="min-w-0 text-right font-medium break-words text-ink tabular-nums">
        {children}
      </span>
    </div>
  );
}

const captureTone = (state: string): BadgeTone => {
  if (state === "streaming") return "ok";
  if (state === "connecting" || state === "waiting-for-signal") return "warn";
  if (
    state === "capture-offline" ||
    state === "capture-unplugged" ||
    state === "device-busy" ||
    state === "capture-error" ||
    state === "mode-rejected"
  ) {
    return "danger";
  }
  return "neutral";
};

export function Diagnostics() {
  const [report, setReport] = useState<DiagnosticsReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [exportError, setExportError] = useState<string | null>(null);
  const [exporting, setExporting] = useState(false);
  const [sessionExpired, setSessionExpired] = useState(false);
  const [lastUpdated, setLastUpdated] = useState<number | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  useEffect(() => {
    let disposed = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let controller: AbortController | undefined;

    const load = async (initial: boolean) => {
      controller = new AbortController();
      try {
        const response = await fetch("/flint/diagnostics", {
          cache: "no-store",
          credentials: "same-origin",
          signal: controller.signal,
        });
        if (response.status === 401) {
          if (!disposed) {
            setSessionExpired(true);
            setError("Session expired. Sign in again to view diagnostics.");
            setLoading(false);
          }
          return;
        }
        if (!response.ok) throw new Error("Request failed");
        const next = parseReport(await response.json());
        if (disposed) return;
        setReport(next);
        setError(null);
        setExportError(null);
        setSessionExpired(false);
        setLastUpdated(Date.now());
        setLoading(false);
      } catch (err) {
        if (disposed) return;
        if (err instanceof DOMException && err.name === "AbortError") return;
        setError(
          initial
            ? "Could not load diagnostics from the device."
            : "Could not refresh diagnostics. Retrying automatically.",
        );
        setLoading(false);
      }
      if (!disposed) {
        timer = setTimeout(() => void load(false), 4000);
      }
    };

    void load(true);
    return () => {
      disposed = true;
      if (timer) clearTimeout(timer);
      controller?.abort();
    };
  }, [reloadKey]);

  const refresh = () => setReloadKey(value => value + 1);

  const exportSnapshot = async () => {
    if (exporting) return;
    setExporting(true);
    setExportError(null);
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 10000);
    try {
      const response = await fetch("/flint/diagnostics", {
        cache: "no-store",
        credentials: "same-origin",
        signal: controller.signal,
      });
      if (response.status === 401) {
        if (mounted.current) {
          setSessionExpired(true);
          setError("Session expired. Sign in again to view diagnostics.");
        }
        return;
      }
      if (!response.ok) throw new Error("Request failed");
      const safeReport = parseReport(await response.json());
      if (!mounted.current) return;
      const blob = new Blob([`${JSON.stringify(safeReport, null, 2)}\n`], {
        type: "application/json",
      });
      const url = URL.createObjectURL(blob);
      try {
        const link = document.createElement("a");
        const stamp = new Date()
          .toISOString()
          .replace(/[-:]/g, "")
          .replace(/\.\d+Z$/, "Z");
        link.href = url;
        link.download = `routerkvm-diagnostics-${stamp}.json`;
        link.rel = "noopener";
        link.style.display = "none";
        document.body.appendChild(link);
        link.click();
        link.remove();
      } finally {
        window.setTimeout(() => URL.revokeObjectURL(url), 1500);
      }
    } catch (err) {
      if (mounted.current) {
        if (err instanceof DOMException && err.name === "AbortError") {
          setExportError("Export timed out. Try again.");
        } else {
          setExportError("Could not export diagnostics. Try again.");
        }
      }
    } finally {
      window.clearTimeout(timeout);
      if (mounted.current) setExporting(false);
    }
  };

  const mqttTone: BadgeTone = !report?.mqtt.enabled
    ? "neutral"
    : report.mqtt.connected
      ? "ok"
      : "warn";
  const mqttLabel = !report
    ? ""
    : !report.mqtt.enabled
      ? "Disabled"
      : report.mqtt.connected
        ? "Connected"
        : "Enabled, disconnected";

  return (
    <section className="space-y-4" aria-label="App diagnostics">
      <div className="flex flex-wrap items-end justify-between gap-3 px-1">
        <div className="min-w-0 space-y-0.5">
          <h2 className="text-[15px] leading-6 font-semibold text-ink md:text-sm md:leading-5">
            App diagnostics
          </h2>
          <p className="text-[13px] leading-5 text-ink-subtle md:text-[12.5px]">
            App-only memory, capture and redacted request counters. No paths, queries, user data or
            secrets are recorded.
          </p>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          <button type="button" className={buttonClass} onClick={refresh} disabled={loading}>
            Refresh
          </button>
          <button
            type="button"
            className={primaryButtonClass}
            onClick={() => void exportSnapshot()}
            disabled={exporting || sessionExpired}
          >
            {exporting ? "Exporting..." : "Export JSON"}
          </button>
        </div>
      </div>

      {(error || exportError) && (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-red-600/10 px-4 py-3 text-[13px] leading-5 text-danger-ink ring-1 ring-red-600/20"
        >
          <p className="min-w-0 flex-1 break-words">{exportError ?? error}</p>
          {sessionExpired ? (
            <a href="/login-local?reason=session_expired" className={buttonClass}>
              Sign in again
            </a>
          ) : (
            <button type="button" className={buttonClass} onClick={refresh}>
              Retry
            </button>
          )}
        </div>
      )}

      {loading && !report && (
        <div
          aria-busy="true"
          aria-label="Loading diagnostics"
          className="grid gap-3 sm:grid-cols-2"
        >
          {[0, 1, 2, 3].map(index => (
            <div key={index} className="h-48 animate-pulse rounded-xl bg-surface" />
          ))}
        </div>
      )}

      {report && (
        <>
          <div className="grid gap-3 sm:grid-cols-2">
            <DiagnosticsCard title="Application">
              <DiagnosticsRow label="Uptime">
                {formatDuration(report.uptime_seconds)}
              </DiagnosticsRow>
              <DiagnosticsRow label="App version">{report.app.version || "–"}</DiagnosticsRow>
              <DiagnosticsRow label="Revision">
                <span className="font-mono text-[12px]">{report.app.revision || "–"}</span>
              </DiagnosticsRow>
              <DiagnosticsRow label="Go runtime">{report.app.go_version || "–"}</DiagnosticsRow>
              <DiagnosticsRow label="MQTT">
                <Badge tone={mqttTone}>{mqttLabel}</Badge>
              </DiagnosticsRow>
            </DiagnosticsCard>

            <DiagnosticsCard title="App memory">
              <DiagnosticsRow label="Heap in use">
                {formatBytes(report.memory.heap_inuse_bytes)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Heap allocated">
                {formatBytes(report.memory.heap_alloc_bytes)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Heap objects">
                {formatNumber(report.memory.heap_objects)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Runtime memory">
                {formatBytes(report.memory.sys_bytes)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Memory limit">
                {report.memory.memory_limit_bytes > 0
                  ? formatBytes(report.memory.memory_limit_bytes)
                  : "Not set"}
              </DiagnosticsRow>
              <DiagnosticsRow label="Goroutines">
                {formatNumber(report.memory.goroutines)}
              </DiagnosticsRow>
              <DiagnosticsRow label="GC cycles">
                {formatNumber(report.memory.num_gc)}
              </DiagnosticsRow>
              <DiagnosticsRow label="GC pause total">
                {formatPause(report.memory.gc_pause_total_ms)}
              </DiagnosticsRow>
            </DiagnosticsCard>

            <DiagnosticsCard title="Capture">
              <DiagnosticsRow label="State">
                <Badge tone={captureTone(report.capture.state)}>
                  {report.capture.state.replaceAll("-", " ")}
                </Badge>
              </DiagnosticsRow>
              <DiagnosticsRow label="Viewers">
                {formatNumber(report.capture.viewers)} / {formatNumber(report.capture.max_viewers)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Frames published">
                {formatNumber(report.capture.frames)}
              </DiagnosticsRow>
              <DiagnosticsRow label="JPEG bytes published">
                {formatBytes(report.capture.bytes)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Last frame age">
                {formatFrameAge(report.capture.last_frame_age_ms)}
              </DiagnosticsRow>
            </DiagnosticsCard>

            <DiagnosticsCard title="Viewer leases">
              <DiagnosticsRow label="Outstanding leases">
                {formatNumber(report.viewers.leases)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Pending claim">
                {formatNumber(report.viewers.pending)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Active streams">
                {formatNumber(report.viewers.active)}
              </DiagnosticsRow>
              <DiagnosticsRow label="Concurrent viewer limit">
                {formatNumber(report.capture.max_viewers)}
              </DiagnosticsRow>
              <p className="pt-1 text-[12px] leading-5 text-ink-subtle">
                Lease counts only. Lease IDs, session cookies and client addresses are never
                exposed.
              </p>
            </DiagnosticsCard>
          </div>

          <section className="rounded-xl bg-surface p-4" aria-label="Redacted request log">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div>
                <h3 className="text-[13px] leading-5 font-semibold text-ink">Recent requests</h3>
                <p className="text-[12px] leading-5 text-ink-subtle">
                  Fixed method and route categories only. Showing the latest{" "}
                  {formatNumber(report.http.retained)} of {formatNumber(report.http.capacity)}{" "}
                  retained events ({formatNumber(report.http.total)} total,{" "}
                  {formatNumber(report.http.dropped)} rotated out).
                </p>
              </div>
            </div>

            <div className="mt-3 flex flex-wrap gap-1.5">
              {Object.entries(report.http.by_category)
                .filter(([, count]) => count > 0)
                .sort((a, b) => b[1] - a[1])
                .map(([category, count]) => (
                  <span
                    key={`category-${category}`}
                    className="rounded-md bg-surface-strong px-2 py-1 font-mono text-[11px] leading-none text-ink-muted"
                  >
                    {category} · {formatNumber(count)}
                  </span>
                ))}
              {Object.entries(report.http.by_method)
                .filter(([, count]) => count > 0)
                .sort((a, b) => b[1] - a[1])
                .map(([method, count]) => (
                  <span
                    key={`method-${method}`}
                    className="rounded-md bg-surface-strong px-2 py-1 font-mono text-[11px] leading-none text-ink-muted"
                  >
                    {method} · {formatNumber(count)}
                  </span>
                ))}
            </div>

            {report.http.events.length === 0 ? (
              <p className="mt-3 rounded-lg bg-control px-3 py-4 text-center text-[12.5px] text-ink-subtle ring-1 ring-line ring-inset">
                No app requests recorded yet.
              </p>
            ) : (
              <div className="mt-3 max-h-72 overflow-auto rounded-lg ring-1 ring-line ring-inset">
                <table className="w-full border-collapse text-left text-[12.5px]">
                  <thead className="sticky top-0 bg-surface-strong text-[11px] tracking-wide text-ink-subtle uppercase">
                    <tr>
                      <th scope="col" className="px-3 py-2 font-medium">
                        Time
                      </th>
                      <th scope="col" className="px-3 py-2 font-medium">
                        Method
                      </th>
                      <th scope="col" className="px-3 py-2 font-medium">
                        Category
                      </th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-line">
                    {report.http.events.map((event, index) => (
                      <tr key={`${event.at}-${String(index)}`} className="bg-surface">
                        <td className="px-3 py-1.5 font-mono text-[11.5px] whitespace-nowrap text-ink-muted">
                          {formatTime(event.at)}
                        </td>
                        <td className="px-3 py-1.5">
                          <Badge tone="neutral">{event.method}</Badge>
                        </td>
                        <td className="px-3 py-1.5 font-mono text-[11.5px] text-ink-muted">
                          {event.category}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>

          <p className="px-1 text-[12px] leading-5 text-ink-subtle">
            Generated {formatDateTime(report.generated_at)}
            {lastUpdated !== null
              ? ` · checked ${new Date(lastUpdated).toLocaleTimeString()}`
              : ""}{" "}
            · auto-refresh every 4 seconds · app-only data stays on this device until you export it.
          </p>
        </>
      )}
    </section>
  );
}
