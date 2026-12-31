import { useEffect, useState } from "react";

import { Button } from "@components/Button";
import { InlineError } from "@components/InlineError";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { TextAreaWithLabel } from "@components/TextArea";

import { useCrashWatch } from "./crashWatch";
import { targetURL } from "./target-selection";

type State = { armed: boolean; bytes: number; frames: { at: number; id: number }[] | null };
const endpoint = (extra: Record<string, string>) =>
  targetURL("/flint/replay?" + new URLSearchParams(extra));
export default function FrameHistory() {
  const alerts = useCrashWatch();
  const [state, set] = useState<State | null>(null),
    [id, select] = useState(0),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const refresh = async (signal?: AbortSignal) => {
    const r = await fetch(endpoint({}), { signal, cache: "no-store" });
    if (!r.ok) throw Error("Recorder status unavailable");
    const data = await r.json();
    if (!signal?.aborted) set(data);
  };
  useEffect(() => {
    const a = new AbortController();
    const poll = () =>
      void refresh(a.signal).catch(e => {
        if (!a.signal.aborted) setError(e.message);
      });
    poll();
    const timer = setInterval(poll, 2500);
    return () => {
      a.abort();
      clearInterval(timer);
    };
  }, []);
  async function action(v: string) {
    setBusy(true);
    try {
      const r = await fetch(endpoint({ action: v }), { method: "POST" });
      if (!r.ok) throw Error("Recorder unavailable for this source or session.");
      select(0);
      setError("");
      await refresh();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Unable to change recorder state");
    } finally {
      setBusy(false);
    }
  }
  const frames = state?.frames ?? [],
    chosen = frames.find(f => f.id === id) ?? frames.at(-1);
  return (
    <>
      <SettingsSection
        title="Recent HDMI frames"
        footer="When armed, capture can continue after you close the viewer. Logout or expiry clears the in-memory history."
      >
        <SettingsItem
          title="Frame recorder"
          badge={state?.armed ? "Armed" : undefined}
          badgeTheme="warning"
          description="Keep up to one minute of frames in RAM (8 MiB). Stops automatically after ten minutes."
          action={
            <Button
              size="SM"
              theme="light"
              disabled={!state}
              loading={busy}
              text={state?.armed ? "Disarm and clear" : "Arm for 10 minutes"}
              onClick={() => void action(state?.armed ? "clear" : "arm")}
            />
          }
        />
        {error && (
          <InlineError
            text={error}
            onRetry={() =>
              void refresh()
                .then(() => setError(""))
                .catch(e => setError(e.message))
            }
          />
        )}
        {state?.armed && (
          <SettingsItem
            title="Buffered frames"
            description={frames.length + " frames · " + (state.bytes / 1048576).toFixed(1) + " MiB"}
            action={
              chosen && (
                <Select
                  aria-label="Review frame"
                  size="SM"
                  value={String(chosen.id)}
                  options={frames.map(f => ({
                    value: String(f.id),
                    label: new Date(f.at).toLocaleTimeString(),
                  }))}
                  onChange={v => select(Number(v))}
                />
              )
            }
          />
        )}
        {state?.armed && chosen && (
          <div>
            <img
              className="mx-auto max-h-60 rounded-lg object-contain"
              alt="Selected recent HDMI frame"
              src={endpoint({ frame: String(chosen.id) })}
            />
          </div>
        )}
      </SettingsSection>
      <SettingsSection title="Stream alerts">
        <SettingsItem
          title="Watch for stalls and crash text"
          description="Runs only in this visible browser. Sends event types to MQTT, never frames or recognized text. A stalled stream doesn't prove the target crashed."
        >
          <Switch
            checked={alerts.enabled}
            onChange={e =>
              useCrashWatch.setState({
                enabled: e.target.checked,
                note: e.target.checked ? "Watching in this browser" : "Off",
              })
            }
          />
        </SettingsItem>
        {alerts.enabled && (
          <div>
            <TextAreaWithLabel
              label="Match phrases"
              description="One phrase per line."
              rows={3}
              value={alerts.pattern}
              maxLength={808}
              onChange={e => useCrashWatch.setState({ pattern: e.target.value })}
            />
            <p role="status" className="mt-2 text-xs text-ink-subtle">
              {alerts.note}
            </p>
          </div>
        )}
      </SettingsSection>
    </>
  );
}
