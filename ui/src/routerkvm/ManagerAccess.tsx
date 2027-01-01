import { useCallback, useEffect, useState } from "react";

import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { CopyField } from "@components/CopyField";
import { InlineError } from "@components/InlineError";
import { InputFieldWithLabel } from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

import { fetchJSON } from "./ConsoleAddress";
import { errorMessage } from "./securityRpc";

type Access = { accessId: string; slot: string; name: string; role: "view" | "control" };
type Session = {
  sessionId: string;
  role: string;
  slot: string;
  host: string;
  accessId?: string;
  current: boolean;
  lastActive?: string;
};
type Slot = { slot: string; name: string };
type Operation =
  | { kind: "create" }
  | { kind: "credential"; row: Access }
  | { kind: "session"; row: Session };

export function ManagerAccess() {
  const [slots, setSlots] = useState<Slot[]>([]),
    [sessions, setSessions] = useState<Session[]>([]),
    [credentials, setCredentials] = useState<Access[]>([]);
  const [op, setOp] = useState<Operation | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [loaded, setLoaded] = useState(false);
  const [slot, setSlot] = useState(""),
    [name, setName] = useState(""),
    [role, setRole] = useState<"view" | "control">("view"),
    [password, setPassword] = useState(""),
    [nextPassword, setNextPassword] = useState(""),
    [created, setCreated] = useState("");
  const refresh = useCallback(async (signal?: AbortSignal) => {
    try {
      const [a, b, c] = await Promise.all([
        fetchJSON<{ sessions: Session[] }>("/routerkvm/sessions", { signal }),
        fetchJSON<{ credentials: Access[] }>("/routerkvm/target-access", { signal }),
        fetchJSON<Slot[]>("/routerkvm/consoles", { signal }),
      ]);
      if (signal?.aborted) return;
      setSessions(a.sessions);
      setCredentials(b.credentials);
      setSlots(c);
      setLoaded(true);
      setError("");
    } catch (e) {
      if (!signal?.aborted) setError(errorMessage(e));
    }
  }, []);
  useEffect(() => {
    const c = new AbortController();
    void refresh(c.signal);
    return () => c.abort();
  }, [refresh]);
  const slotName = (id: string) => slots.find(x => x.slot === id)?.name || id;
  function show(x: Operation | null) {
    if (busy) return;
    setError("");
    setOp(x);
    setPassword("");
    setNextPassword("");
    setName("");
    setSlot(slots[0]?.slot || "");
    setRole("view");
  }
  async function submit() {
    if (!op || busy) return;
    if (
      !password ||
      (op.kind === "create" &&
        (!slot ||
          !name.trim() ||
          new TextEncoder().encode(nextPassword).length < 8 ||
          new TextEncoder().encode(nextPassword).length > 72))
    ) {
      setError("Complete the required fields and confirm your owner password.");
      return;
    }
    const url = op.kind === "session" ? "/routerkvm/sessions" : "/routerkvm/target-access";
    const data =
      op.kind === "session"
        ? { sessionId: op.row.sessionId, password }
        : op.kind === "credential"
          ? { action: "revoke", accessId: op.row.accessId, password }
          : {
              action: "create",
              slot,
              name: name.trim(),
              role,
              newPassword: nextPassword,
              password,
            };
    setBusy(true);
    setError("");
    try {
      const response = await fetch(url, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(data),
      });
      const result = await response.json().catch(() => ({}));
      if (!response.ok) throw Error(result.error || "The manager could not save this change.");
      if (op.kind === "create") setCreated(result.accessId);
      setOp(null);
      setPassword("");
      setNextPassword("");
      await refresh();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SettingsSection
        title="Active sessions"
        description="Revoke one session without signing out other browsers."
        action={{ text: "Refresh", onClick: () => void refresh() }}
      >
        {error && !op && <InlineError text={error} onRetry={() => void refresh()} />}
        {!loaded && !error && <SettingsItem title="Loading sessions" loading />}
        {sessions.map(row => (
          <SettingsItem
            key={row.sessionId}
            title={row.slot ? slotName(row.slot) : "Installation manager"}
            description={[
              row.host,
              row.role,
              row.lastActive && Number.isFinite(Date.parse(row.lastActive))
                ? "Last active " + new Date(row.lastActive).toLocaleString()
                : "",
            ]
              .filter(Boolean)
              .join(" · ")}
            badge={row.current ? "This browser" : undefined}
            action={
              !row.current && (
                <Button
                  size="SM"
                  theme="light"
                  text="Revoke"
                  aria-label={"Revoke session for " + (slotName(row.slot) || "manager")}
                  onClick={() => show({ kind: "session", row })}
                />
              )
            }
          />
        ))}
      </SettingsSection>
      <SettingsSection
        title="Console access"
        description="Give someone access to one KVM without sharing the owner password."
        action={
          slots.length
            ? { text: "Grant access", onClick: () => show({ kind: "create" }) }
            : undefined
        }
      >
        {!credentials.length && (
          <SettingsItem
            title={loaded ? "No separate console credentials" : "Loading console access"}
            loading={!loaded && !error}
          />
        )}
        {credentials.map(row => (
          <SettingsItem
            key={row.accessId}
            title={row.name}
            description={
              slotName(row.slot) + " · " + (row.role === "view" ? "View only" : "View and control")
            }
            action={
              <Button
                size="SM"
                theme="light"
                text="Revoke"
                onClick={() => show({ kind: "credential", row })}
              />
            }
          />
        ))}
      </SettingsSection>
      <ConfirmDialog
        open={!!op}
        onClose={() => show(null)}
        variant={op?.kind === "create" ? "info" : "danger"}
        title={
          op?.kind === "create"
            ? "Grant console access"
            : op?.kind === "credential"
              ? "Revoke console access?"
              : "Revoke this session?"
        }
        description={
          op?.kind === "create"
            ? "This login works only at the selected KVM address."
            : "The affected access ends immediately."
        }
        confirmText={op?.kind === "create" ? "Create access" : "Revoke"}
        isConfirming={busy}
        onConfirm={() => void submit()}
      >
        {op?.kind === "create" && (
          <>
            <InputFieldWithLabel
              label="Access label"
              value={name}
              onChange={e => setName(e.target.value)}
              autoComplete="off"
            />
            <Select
              aria-label="KVM"
              value={slot}
              options={slots.map(s => ({ value: s.slot, label: s.name }))}
              onChange={setSlot}
            />
            <Select
              aria-label="Console access role"
              value={role}
              options={[
                { value: "view", label: "View only" },
                { value: "control", label: "View and control" },
              ]}
              onChange={v => setRole(v === "control" ? "control" : "view")}
            />
            <InputFieldWithLabel
              label="Separate console password"
              description="Use 8–72 bytes. Share privately with its recipient."
              type="password"
              autoComplete="new-password"
              value={nextPassword}
              onChange={e => setNextPassword(e.target.value)}
            />
          </>
        )}
        <InputFieldWithLabel
          label="Current owner password"
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={e => setPassword(e.target.value)}
        />
        {error && <InlineError text={error} />}
      </ConfirmDialog>
      <ConfirmDialog
        open={!!created}
        onClose={() => setCreated("")}
        onConfirm={() => setCreated("")}
        cancelText={null}
        confirmText="Done"
        title="Console access created"
        description="At this KVM’s HTTPS address, use the access label (or this ID) and the separate password."
      >
        <CopyField value={created} />
      </ConfirmDialog>
    </>
  );
}
