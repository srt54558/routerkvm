import { useEffect, useState } from "react";

import type { AgentRole, AgentToken } from "@components/AgentAccessSettings";
import { CheckboxWithLabel } from "@components/Checkbox";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { InlineError } from "@components/InlineError";
import { InputFieldWithLabel } from "@components/InputField";
import { Select } from "@components/Select";

import { securityRpc, errorMessage } from "./securityRpc";

const roles: AgentRole[] = ["view", "control", "admin"];
const permissions: [string, string, AgentRole][] = [
  ["view", "See the screen", "view"],
  ["diagnostics", "Read diagnostics", "view"],
  ["input", "Request input", "control"],
  ["media", "Use media", "control"],
  ["power", "Request power actions", "control"],
  ["settings", "Change settings", "admin"],
  ["devices", "Manage targets", "admin"],
  ["integrations", "Manage integrations", "admin"],
];
const toggle = (values: string[], value: string) =>
  values.includes(value) ? values.filter(v => v !== value) : [...values, value];

export function TokenPermissions({
  token,
  onClose,
  onSaved,
}: {
  token: AgentToken;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [role, setRole] = useState<AgentRole>(token.role);
  const [scopes, setScopes] = useState(
    token.scopes?.length ? token.scopes : ["view", "diagnostics"],
  );
  const [slots, setSlots] = useState(token.slots?.length ? token.slots : ["default"]);
  const [profiles, setProfiles] = useState<{ id: string; name: string }[]>([]);
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [profileError, setProfileError] = useState("");
  useEffect(() => {
    const c = new AbortController();
    void fetch("/routerkvm/targets", { cache: "no-store", signal: c.signal })
      .then(async r => {
        if (!r.ok) throw Error();
        const p = await r.json();
        if (!Array.isArray(p.profiles)) throw Error();
        setProfiles(p.profiles.map(({ id, name }: { id: string; name: string }) => ({ id, name })));
      })
      .catch(() => {
        if (!c.signal.aborted)
          setProfileError(
            "Could not load target names. Existing target permissions are preserved.",
          );
      });
    return () => c.abort();
  }, []);
  const scopeOptions = permissions.filter(
    ([, , minimum]) => roles.indexOf(role) >= roles.indexOf(minimum),
  );
  const targets = Array.from(
    new Map([
      ...slots.filter(id => id !== "*").map(id => [id, id] as const),
      ...profiles.map(p => [p.id, p.name] as const),
    ]),
  );
  const changeRole = (next: AgentRole) => {
    setRole(next);
    if (next !== "admin")
      setScopes(current =>
        current.filter(scope =>
          permissions.some(
            ([key, , min]) => scope === key && roles.indexOf(next) >= roles.indexOf(min),
          ),
        ),
      );
  };
  async function save() {
    if (busy) return;
    if (!password || !scopes.length || !slots.length) {
      setError("Choose at least one permission and target, then confirm your current password.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await securityRpc("setApiTokenPolicy", { id: token.id, role, scopes, slots, password });
      onSaved();
      onClose();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setPassword("");
      setBusy(false);
    }
  }
  return (
    <ConfirmDialog
      open
      onClose={() => {
        if (!busy) onClose();
      }}
      title={`Permissions for ${token.name}`}
      description="Changes take effect immediately without replacing the token."
      wide
      confirmText="Save permissions"
      isConfirming={busy}
      onConfirm={() => void save()}
    >
      <Select
        label="Role"
        value={role}
        onChange={s => changeRole(s as AgentRole)}
        options={roles.map(value => ({ value, label: value[0].toUpperCase() + value.slice(1) }))}
        fullWidth
      />
      <fieldset className="space-y-2">
        <legend className="mb-1 font-medium text-ink">Allowed actions</legend>
        {role === "admin" && (
          <CheckboxWithLabel
            label="All app permissions"
            description="Includes future app actions. Never grants router administration."
            checked={scopes.includes("*")}
            onChange={e => setScopes(e.target.checked ? ["*"] : [])}
          />
        )}
        {!scopes.includes("*") && (
          <div className="grid gap-2 sm:grid-cols-2 [&>label]:justify-start">
            {scopeOptions.map(([key, label]) => (
              <CheckboxWithLabel
                key={key}
                label={label}
                checked={scopes.includes(key)}
                onChange={() => setScopes(toggle(scopes, key))}
              />
            ))}
          </div>
        )}
      </fieldset>
      <fieldset className="space-y-2">
        <legend className="mb-1 font-medium text-ink">Targets</legend>
        <CheckboxWithLabel
          label="All current and future targets"
          checked={slots.includes("*")}
          onChange={e => setSlots(e.target.checked ? ["*"] : [])}
        />
        {!slots.includes("*") && (
          <div className="grid gap-2 sm:grid-cols-2 [&>label]:justify-start">
            {targets.map(([id, name]) => (
              <CheckboxWithLabel
                key={id}
                label={name}
                checked={slots.includes(id)}
                onChange={() => setSlots(toggle(slots, id))}
              />
            ))}
          </div>
        )}
        {profileError && <InlineError text={profileError} />}
      </fieldset>
      <InputFieldWithLabel
        label="Current password"
        type="password"
        autoComplete="current-password"
        value={password}
        onChange={e => {
          setPassword(e.target.value);
          setError("");
        }}
      />
      {error && <InlineError text={error} />}
    </ConfirmDialog>
  );
}
