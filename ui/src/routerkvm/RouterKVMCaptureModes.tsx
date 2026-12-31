import {targetURL} from "./target-selection";
import { useCallback, useEffect, useState } from "react";
import { SettingsItem } from "@components/SettingsItem";
import { Select } from "@components/Select";

type Mode = { width: number; height: number; fps: number };
type ModeState = {
  selected: Mode;
  active: (Mode & { interval100ns: number }) | null;
  sourceFPS: number;
  sourceBPS: number;
  modes?: Mode[];
  discoveryError?: string;
};

const key = (m: Mode) => `${m.width}x${m.height}@${m.fps}`;
const label = (m: Mode) => `${m.width} × ${m.height} · ${m.fps} fps`;

export default function RouterKVMCaptureModes() {
  const [state, setState] = useState<ModeState | null>(null);
  const [busy, setBusy] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [actionError, setActionError] = useState("");

  const refresh = useCallback(async (signal: AbortSignal) => {
    const response = await fetch(targetURL("/flint/capture-modes"), { signal, cache: "no-store" });
    if (!response.ok) throw Error(response.status === 401 ? "Session expired" : "Capture modes unavailable");
    const data = (await response.json()) as ModeState;
    if (!signal.aborted) {
      setState(data);
      setLoadError("");
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const load = () =>
      refresh(controller.signal).catch(e => {
        if (!controller.signal.aborted) setLoadError(e instanceof Error ? e.message : "Capture modes unavailable");
      });
    void load();
    const timer = setInterval(() => void load(), 2000);
    return () => {
      controller.abort();
      clearInterval(timer);
    };
  }, [refresh]);

  const change = async (value: string) => {
    const selected = state?.modes?.find(x => key(x) === value);
    if (!selected || busy) return;
    setBusy(true);
    setActionError("");
    try {
      const response = await fetch(targetURL("/flint/capture-modes"), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(selected),
      });
      const data = (await response.json().catch(() => ({}))) as Partial<ModeState> & { error?: string };
      if (!response.ok) throw Error(data.error || "Capture mode was not applied");
      if (!data.selected) throw Error("Capture mode response was invalid");
      setState(data as ModeState);
    } catch (e) {
      setActionError(e instanceof Error ? e.message : "Capture mode was not applied");
    } finally {
      setBusy(false);
    }
  };

  const measured =
    state?.active && state.sourceFPS > 0
      ? ` · ${state.sourceFPS.toFixed(1)} fps, ${(state.sourceBPS / 1e6).toFixed(2)} Mbps measured`
      : state?.active
        ? " · measuring source frames"
        : "";
  const reported = state?.active
    ? `Active ${label(state.active)}${measured}.`
    : "No active capture at last check.";
  const error = actionError || loadError || state?.discoveryError || "";

  return (
    <SettingsItem
      title="Capture mode"
      description={
        error ||
        `${reported} Modes come from the attached card. Changes apply to all viewers and revert if the new stream cannot be confirmed.`
      }
    >
      <Select
        size="SM"
        data-testid="flint-capture-mode"
        disabled={busy || !state?.modes?.length}
        value={state ? key(state.selected) : ""}
        options={(state?.modes || []).map(m => ({ value: key(m), label: label(m) }))}
        onChange={v => void change(v)}
      />
    </SettingsItem>
  );
}
