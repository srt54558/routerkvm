import { useCallback, useEffect, useState } from "react";

import notifications from "@/notifications";
import { Button, LinkButton } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { InlineError } from "@components/InlineError";
import InputField from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsPanels } from "@components/SettingsPanels";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";

import {
  type Target,
  type Candidate,
  type Binding,
  type Registry,
  key,
  description,
  read,
  viewUrl,
  endpoint,
} from "./target-model";
import { currentTarget } from "./target-selection";
import { Fleet, AddressPlan } from "./TargetPreviews";
import { TargetRecovery } from "./TargetRecovery";
import { useRouterKVMTransport } from "./transport";
import { announceTargetSave, useTargetChoices } from "./useTargetChoices";
function Pair({
  kind,
  value,
  inventory,
  onChange,
  label,
}: {
  kind: string;
  value?: Binding;
  inventory: Candidate[];
  onChange: (value?: Binding) => void;
  label: string;
}) {
  const choices = inventory.filter(x => x.kind === kind);
  return (
    <Select
      size="SM"
      aria-label={label}
      value={key(value)}
      options={[
        { value: "", label: "Not paired" },
        ...(value && !choices.some(x => key(x) === key(value))
          ? [{ value: key(value), label: "Disconnected · " + description(value) }]
          : []),
        ...choices.map(x => ({ value: key(x), label: description(x) })),
      ]}
      onChange={choice => {
        const b = choices.find(x => key(x) === choice);
        onChange(
          b
            ? {
                controller: b.controller,
                path: b.path,
                interface: b.interface,
                vidpid: b.vidpid,
                serial: b.serial,
              }
            : undefined,
        );
      }}
    />
  );
}

export default function TargetSettings() {
  const paused = useRouterKVMTransport(s => s.paused);
  const [registry, setRegistry] = useState<Registry | null>(null),
    [inventory, setInventory] = useState<Candidate[]>([]),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [focus, select] = useState(() => currentTarget().slot),
    [dirty, mark] = useState(false),
    [remove, askRemove] = useState(false),
    [dedicated, setDedicated] = useState(false);
  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const [r, i] = await Promise.all([
        read<Registry>(endpoint, signal),
        read<Candidate[]>("/routerkvm/usb-inventory", signal),
      ]);
      if (signal?.aborted) return;
      setRegistry(r);
      setInventory(i);
      setError("");
      mark(false);
    } catch (e) {
      if (!signal?.aborted) setError(String(e));
    }
  }, []);
  useEffect(() => {
    const c = new AbortController();
    void load(c.signal);
    void fetch("/flint/platform", { cache: "no-store", signal: c.signal })
      .then(r => (r.ok ? r.json() : null))
      .then(p => {
        if (!c.signal.aborted && typeof p?.dedicatedTarget === "string") setDedicated(true);
      })
      .catch(() => {});
    return () => c.abort();
  }, [load]);
  const p = registry?.profiles.find(x => x.id === focus) ?? registry?.profiles[0];
  function update(r: Registry) {
    setRegistry(r);
    mark(true);
  }
  function edit(t: Target) {
    if (!registry) return;
    if (!t.hid || t.monitors.length !== 1 || t.monitors[0].id !== "primary")
      t = { ...t, singleScreenPointer: false };
    update({ ...registry, profiles: registry.profiles.map(x => (x.id === t.id ? t : x)) });
  }
  function add(temp: boolean, template?: Target) {
    if (!registry) return;
    const id = (temp ? "temp-" : "host-") + crypto.randomUUID().slice(0, 8);
    update({
      ...registry,
      profiles: [
        ...registry.profiles,
        {
          id,
          name: template ? "Guest on " + template.name : temp ? "Temporary target" : "New target",
          temporary: temp,
          replaces: template?.id,
          monitors: template?.monitors.map(x => ({ ...x })) ?? [],
          hid: template?.hid,
        },
      ],
    });
    select(id);
  }
  async function save() {
    setBusy(true);
    try {
      const r = await fetch(endpoint, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(registry),
      });
      if (!r.ok) throw Error((await r.json()).error ?? "Could not save profiles");
      const saved = (await r.json()) as Registry;
      setRegistry(saved);
      announceTargetSave(saved);
      mark(false);
      setError("");
      notifications.success("Targets saved");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not save profiles");
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SettingsPageHeader
        title="Targets & monitors"
        description="Choose which computer each HDMI capture card and input bridge controls."
      />
      {error && <InlineError text={error} onRetry={() => void load()} />}
      {registry && p ? (
        <>
          <SettingsSection title="Target profile">
            <SettingsItem
              title="Target"
              description={
                p.replaces
                  ? "Temporary replacement. Removing it restores the saved pairing."
                  : p.temporary
                    ? "Temporary profile. Removed when the application restarts."
                    : registry.profiles.some(t => t.replaces === p.id)
                      ? "Parked while its temporary replacement is active."
                      : "Settings below apply to this computer."
              }
            >
              <Select
                value={p.id}
                size="SM"
                aria-label="Target"
                onChange={select}
                options={registry.profiles.map(x => ({ value: x.id, label: x.name }))}
              />
            </SettingsItem>
          </SettingsSection>
          <SettingsPanels
            panels={[
              {
                id: "profile",
                label: "Profile",
                content: (
                  <>
                    <SettingsSection title="Computer">
                      <SettingsItem title="Name">
                        <InputField
                          size="SM"
                          value={p.name}
                          onChange={e => edit({ ...p, name: e.target.value })}
                        />
                      </SettingsItem>
                      <SettingsItem
                        title="Wake-on-LAN MAC"
                        description="Optional. Use the network address of this computer, not the capture card."
                      >
                        <InputField
                          size="SM"
                          placeholder="00:11:22:33:44:55"
                          value={p.wakeMac ?? ""}
                          onChange={e => edit({ ...p, wakeMac: e.target.value })}
                        />
                      </SettingsItem>
                    </SettingsSection>
                    <SettingsSection title="Manage profiles">
                      {!dedicated && (
                      <SettingsItem
                        title="New target"
                        description="Create a saved profile or a temporary one for this session."
                        action={
                          <div className="flex flex-wrap gap-2">
                            <Button
                              size="SM"
                              theme="light"
                              text="Add target"
                              onClick={() => add(false)}
                            />
                            <Button
                              size="SM"
                              theme="light"
                              text="Temporary target"
                              onClick={() => add(true)}
                            />
                          </div>
                        }
                      />
                      )}
                      {!p.temporary && !registry.profiles.some(t => t.replaces === p.id) && (
                        <SettingsItem
                          title="Use these ports temporarily"
                          description="Park the current profile while another computer uses its ports."
                          action={
                            <Button
                              size="SM"
                              theme="light"
                              text="Create temporary replacement"
                              onClick={() => add(true, p)}
                            />
                          }
                        />
                      )}
                      {p.id !== "default" && (
                        <SettingsItem
                          title="Remove target"
                          description="The default target cannot be removed."
                          action={
                            <Button
                              size="SM"
                              theme="danger"
                              text="Remove target"
                              onClick={() => askRemove(true)}
                            />
                          }
                        />
                      )}
                    </SettingsSection>
                  </>
                ),
              },
              {
                id: "pairing",
                label: "USB pairing",
                content: (
                  <>
                    <SettingsSection
                      title="Physical ports"
                      footer="Pause other open views before changing USB pairing. Pairing is based on the physical port, not the device number."
                    >
                      <SettingsItem
                        title="Capture in this tab"
                        action={
                          <Button
                            size="SM"
                            theme="light"
                            text={paused ? "Paused" : "Pause for pairing"}
                            disabled={paused}
                            onClick={() => {
                              useRouterKVMTransport.getState().setPaused(true);
                            }}
                          />
                        }
                      />
                      <SettingsItem title="Keyboard and mouse bridge">
                        <Pair
                          label="Keyboard and mouse bridge"
                          kind="serial-candidate"
                          value={p.hid}
                          inventory={inventory}
                          onChange={hid => edit({ ...p, hid, singleScreenPointer: false })}
                        />
                      </SettingsItem>
                      <SettingsItem
                        title="Single-screen pointer"
                        description="Enable only after confirming the primary capture is this computer's only display."
                      >
                        <Switch
                          disabled={
                            !p.hid || p.monitors.length !== 1 || p.monitors[0].id !== "primary"
                          }
                          checked={!!p.singleScreenPointer}
                          onChange={e => edit({ ...p, singleScreenPointer: e.target.checked })}
                        />
                      </SettingsItem>
                    </SettingsSection>
                    {p.monitors.map((m, i) => (
                      <SettingsSection key={m.id} title={m.name || "Monitor"}>
                        <SettingsItem title="Monitor name">
                          <InputField
                            size="SM"
                            value={m.name}
                            onChange={e =>
                              edit({
                                ...p,
                                monitors: p.monitors.map((x, j) =>
                                  i === j ? { ...x, name: e.target.value } : x,
                                ),
                              })
                            }
                          />
                        </SettingsItem>
                        <SettingsItem
                          title="Capture port"
                          action={
                            !dirty ? (
                              <LinkButton
                                size="SM"
                                theme="light"
                                reloadDocument
                                to={viewUrl(p.id, m.id)}
                                text="View"
                              />
                            ) : undefined
                          }
                        >
                          <Pair
                            label={"Capture port for " + m.name}
                            kind="capture"
                            value={m.capture}
                            inventory={inventory}
                            onChange={capture =>
                              edit({
                                ...p,
                                singleScreenPointer: false,
                                monitors: capture
                                  ? p.monitors.map((x, j) => (i === j ? { ...x, capture } : x))
                                  : p.monitors.filter((_, j) => j !== i),
                              })
                            }
                          />
                        </SettingsItem>
                      </SettingsSection>
                    ))}
                    <SettingsSection>
                      <SettingsItem
                        title="Add monitor"
                        description={
                          inventory.some(x => x.kind === "capture")
                            ? "Choose a capture port."
                            : "No capture ports detected."
                        }
                      >
                        <Pair
                          label="Add monitor"
                          kind="capture"
                          inventory={inventory.filter(
                            b => !p.monitors.some(m => key(m.capture) === key(b)),
                          )}
                          onChange={capture => {
                            if (capture)
                              edit({
                                ...p,
                                monitors: [
                                  ...p.monitors,
                                  {
                                    id: p.monitors.some(x => x.id === "primary")
                                      ? "screen-" + crypto.randomUUID().slice(0, 8)
                                      : "primary",
                                    name: "Monitor " + (p.monitors.length + 1),
                                    capture,
                                  },
                                ],
                              });
                          }}
                        />
                      </SettingsItem>
                    </SettingsSection>
                  </>
                ),
              },
              {
                id: "recovery",
                label: "Recovery",
                content: dirty ? (
                  <SettingsSection>
                    <SettingsItem
                      title="Save profile changes first"
                      description="Recovery actions are only available for the saved target configuration."
                    />
                  </SettingsSection>
                ) : (
                  <TargetRecovery key={p.id} slot={p.id} name={p.name} wakeMac={p.wakeMac} />
                ),
              },
              {
                id: "preview",
                label: "Preview",
                content: (
                  <>
                    <Fleet registry={registry} />
                    <AddressPlan />
                  </>
                ),
              },
            ]}
          />
          <div className="flex flex-wrap gap-2">
            <Button
              size="SM"
              theme="primary"
              text="Save profiles"
              disabled={!dirty}
              loading={busy}
              onClick={() => void save()}
            />
            <Button
              size="SM"
              theme="light"
              text="Discard edits"
              disabled={!dirty || busy}
              onClick={() => void load()}
            />
          </div>
          <ConfirmDialog
            open={remove}
            onClose={() => askRemove(false)}
            title={"Remove " + p.name + "?"}
            description="This removes the target from your pending changes. Save profiles to apply."
            variant="danger"
            confirmText="Remove target"
            onConfirm={() => {
              update({ ...registry, profiles: registry.profiles.filter(x => x.id !== p.id) });
              select("default");
              askRemove(false);
            }}
          />
        </>
      ) : (
        !error && (
          <p role="status" className="text-sm text-ink-subtle">
            Loading targets…
          </p>
        )
      )}
    </>
  );
}

export function TargetSwitcher() {
  const choices = useTargetChoices().flatMap(p =>
    p.monitors.map(m => ({ value: p.id + "/" + m.id, label: p.name + " / " + m.name })),
  );
  const p = currentTarget(),
    val = p.slot + "/" + p.monitor;
  if (!choices.length || (choices.length === 1 && choices[0].value === val)) return null;
  return (
    <Select
      size="XS"
      aria-label="Viewing target and monitor"
      className="max-w-40"
      value={val}
      options={
        choices.some(x => x.value === val)
          ? choices
          : [{ value: val, label: "Choose monitor" }, ...choices]
      }
      onChange={v => {
        const [s, m] = v.split("/");
        location.assign(viewUrl(s, m));
      }}
    />
  );
}
