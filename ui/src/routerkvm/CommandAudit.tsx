import { useCallback, useEffect, useState } from "react";

import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { InlineError } from "@components/InlineError";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";

import { securityRpc, errorMessage } from "./securityRpc";

type AuditEvent = {
  seq: number;
  at: string;
  actor: string;
  slot: string;
  operation: string;
  status: string;
  source: string;
};
export function CommandAuditPanel() {
  const [rows, setRows] = useState<AuditEvent[]>([]),
    [paused, setPaused] = useState<boolean | null>(null);
  const [expanded, setExpanded] = useState(false),
    [clear, setClear] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const refresh = useCallback(async () => {
    try {
      setError("");
      const [state, events] = await Promise.all([
        securityRpc<boolean>("getAgentInputPaused"),
        expanded ? securityRpc<AuditEvent[]>("getCommandAudit") : Promise.resolve([]),
      ]);
      setPaused(state);
      setRows(events);
    } catch (e) {
      setError(errorMessage(e));
    }
  }, [expanded]);
  useEffect(() => {
    void refresh();
  }, [refresh]);
  async function change(method: string, params: Record<string, unknown>) {
    if (busy) return;
    setBusy(true);
    try {
      await securityRpc(method, params);
      setClear(false);
      await refresh();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const [slotFilter, setSlotFilter] = useState(""),
    [actorFilter, setActorFilter] = useState("");
  const displayed = rows.filter(
    v => (!slotFilter || v.slot === slotFilter) && (!actorFilter || v.actor === actorFilter),
  );
  const options = (xs: string[], caption: string) => [
    { value: "", label: caption },
    ...Array.from(new Set(xs.filter(Boolean)))
      .sort()
      .map(v => ({ value: v, label: v })),
  ];
  function download() {
    const url = URL.createObjectURL(
        new Blob([JSON.stringify(displayed, null, 2)], { type: "application/json" }),
      ),
      a = document.createElement("a");
    a.href = url;
    a.download = "routerkvm-audit.json";
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 5000);
  }
  return (
    <>
      <SettingsSection title="Agent activity">
        <SettingsItem
          title="Pause agent input"
          description="Stop all agent input requests, without disabling view access."
          loading={paused === null && !error}
        >
          <Switch
            aria-label="Pause agent input"
            checked={paused === true}
            disabled={paused === null || busy}
            onChange={e => void change("setAgentInputPaused", { paused: e.target.checked })}
          />
        </SettingsItem>
        <SettingsItem
          title="Command history"
          description="Recent actions on this router. Typed text and credentials are never recorded."
          action={
            <Button
              size="SM"
              theme="light"
              text={expanded ? "Hide activity" : "View activity"}
              aria-expanded={expanded}
              onClick={() => setExpanded(!expanded)}
            />
          }
        />
        {error && <InlineError text={error} onRetry={() => void refresh()} />}
      </SettingsSection>
      {expanded && (
        <SettingsSection
          title="Recent events"
          description="Stored in memory until the app restarts."
          action={{ text: "Refresh", onClick: () => void refresh() }}
        >
          <div className="flex flex-wrap gap-2">
            <Select
              size="SM"
              aria-label="Filter by KVM"
              value={slotFilter}
              onChange={setSlotFilter}
              options={options(
                rows.map(v => v.slot),
                "All KVMs",
              )}
            />
            <Select
              size="SM"
              aria-label="Filter by actor"
              value={actorFilter}
              onChange={setActorFilter}
              options={options(
                rows.map(v => v.actor),
                "All actors",
              )}
            />
          </div>
          {displayed.length ? (
            <ol className="max-h-80 divide-y divide-line overflow-y-auto">
              {[...displayed].reverse().map(row => (
                <li key={row.seq} className="py-2">
                  <div className="flex items-start justify-between gap-2">
                    <span className="text-[13px] font-medium break-all text-ink">
                      {row.operation}
                    </span>
                    <span className="text-xs text-ink-muted">{row.status}</span>
                  </div>
                  <p className="text-xs text-ink-subtle">
                    <time dateTime={row.at}>{new Date(row.at).toLocaleString()}</time> · {row.actor}{" "}
                    · {row.slot}
                  </p>
                </li>
              ))}
            </ol>
          ) : (
            <p className="text-sm text-ink-subtle">No events to show.</p>
          )}
          <div className="flex flex-wrap gap-2">
            <Button
              size="SM"
              theme="light"
              text="Export shown events"
              disabled={!displayed.length}
              onClick={download}
            />
            <Button
              size="SM"
              theme="blank"
              text="Clear all history"
              disabled={!rows.length}
              onClick={() => setClear(true)}
            />
          </div>
        </SettingsSection>
      )}
      <ConfirmDialog
        open={clear}
        title="Clear command history?"
        description="Recent events will be removed. This can't be undone."
        variant="danger"
        confirmText="Clear history"
        onClose={() => setClear(false)}
        isConfirming={busy}
        onConfirm={() => void change("clearCommandAudit", { confirm: true })}
      />
    </>
  );
}
