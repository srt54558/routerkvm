import { useEffect, useRef, useState } from "react";
// Self-contained app-only diagnostics panel. It consumes the redacted
// /flint/diagnostics snapshot, polls with cleanup, and exports only a
// re-validated, allowlisted copy of the snapshot as a local JSON file.

import { Button, LinkButton } from "@components/Button";
import { InfoRow } from "@components/InfoRow";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";

import { parseReport, type DiagnosticsReport } from "./diagnostics-report";

const formatDuration = (totalSeconds: number) => {
  let seconds = Math.max(0, Math.floor(totalSeconds));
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
  const value = Math.max(0, bytes);
  if (value === 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB"];
  const exponent = Math.min(units.length - 1, Math.floor(Math.log(value) / Math.log(1024)));
  const scaled = value / 1024 ** exponent;
  return `${exponent === 0 ? formatNumber(scaled) : scaled.toFixed(1)} ${units[exponent]}`;
};

const formatNumber = (value: number) => Math.round(Math.max(0, value)).toLocaleString();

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

export function Diagnostics() {
  const [expanded, setExpanded] = useState(false);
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
            setReport(null);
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
          setReport(null);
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

  const rows = report && [
    ["Uptime", formatDuration(report.uptime_seconds)],
    ["Version", report.app.version],
    ["Revision", report.app.revision],
    ["Go runtime", report.app.go_version],
    ["Heap in use", formatBytes(report.memory.heap_inuse_bytes)],
    ["Heap allocated", formatBytes(report.memory.heap_alloc_bytes)],
    ["Heap objects", formatNumber(report.memory.heap_objects)],
    ["Runtime memory", formatBytes(report.memory.sys_bytes)],
    [
      "Memory limit",
      report.memory.memory_limit_bytes ? formatBytes(report.memory.memory_limit_bytes) : "Not set",
    ],
    ["Goroutines", formatNumber(report.memory.goroutines)],
    ["GC cycles", formatNumber(report.memory.num_gc)],
    ["GC pause total", formatPause(report.memory.gc_pause_total_ms)],
    ["Frames published", formatNumber(report.capture.frames)],
    ["JPEG bytes published", formatBytes(report.capture.bytes)],
    ["Last frame age", formatFrameAge(report.capture.last_frame_age_ms)],
    ["Viewer leases", formatNumber(report.viewers.leases)],
    ["Pending claim", formatNumber(report.viewers.pending)],
    ["Active streams", formatNumber(report.viewers.active)],
    ["Generated", formatDateTime(report.generated_at)],
  ];
  return (
    <>
      <SettingsPageHeader
        title="Diagnostics"
        description="Capture health and local app activity."
      />
      <SettingsSection
        title="Application status"
        action={{ text: "Refresh", onClick: refresh, disabled: loading }}
        status={lastUpdated ? formatTime(new Date(lastUpdated).toISOString()) : undefined}
      >
        {(error || exportError) && (
          <SettingsItem
            title="Diagnostics unavailable"
            status="error"
            description={<span role="alert">{exportError ?? error}</span>}
            action={
              sessionExpired ? (
                <LinkButton
                  size="SM"
                  theme="light"
                  to="/login-local?reason=session_expired"
                  text="Sign in"
                />
              ) : (
                <Button size="SM" theme="light" text="Retry" onClick={refresh} />
              )
            }
          />
        )}
        {loading && !report && <SettingsItem title="Loading status" loading />}
        {report && (
          <>
            <SettingsItem
              title="HDMI capture"
              description={
                report.capture.viewers + " of " + report.capture.max_viewers + " viewers"
              }
              badge={report.capture.state.replaceAll("-", " ")}
            />
            <SettingsItem
              title="MQTT"
              badge={
                !report.mqtt.enabled ? "Off" : report.mqtt.connected ? "Connected" : "Disconnected"
              }
            />
            <SettingsItem
              title="Runtime details"
              description="App memory, frame counts and recent request categories."
              action={
                <Button
                  size="SM"
                  theme="light"
                  text={expanded ? "Hide details" : "Show details"}
                  aria-expanded={expanded}
                  onClick={() => setExpanded(!expanded)}
                />
              }
            />
            {expanded && rows && (
              <div className="space-y-2">
                {rows.map(([label, value]) => (
                  <InfoRow key={label} label={label}>
                    {value || "–"}
                  </InfoRow>
                ))}
              </div>
            )}
            <SettingsItem
              title="Redacted snapshot"
              description="App counters without credentials, client addresses or screen content."
              action={
                <Button
                  size="SM"
                  theme="light"
                  text="Export JSON"
                  loading={exporting}
                  disabled={sessionExpired}
                  onClick={() => void exportSnapshot()}
                />
              }
            />
          </>
        )}
      </SettingsSection>
      {expanded && report && (
        <SettingsSection
          title="Recent requests"
          description={
            report.http.retained +
            " retained of " +
            report.http.total +
            " requests. Only route categories are recorded."
          }
        >
          {report.http.events.length ? (
            <div className="max-h-64 space-y-2 overflow-y-auto">
              {report.http.events.map((e, i) => (
                <InfoRow key={e.at + ":" + i} label={formatTime(e.at)}>
                  {e.method} · {e.category}
                </InfoRow>
              ))}
            </div>
          ) : (
            <SettingsItem title="No requests recorded" />
          )}
        </SettingsSection>
      )}
    </>
  );
}
