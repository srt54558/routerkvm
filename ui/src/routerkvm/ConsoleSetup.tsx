import { useEffect, useState } from "react";

import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { FlowPage } from "@components/FlowPage";
import { InlineError } from "@components/InlineError";
import { InputFieldWithLabel } from "@components/InputField";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

import { fetchJSON } from "./ConsoleAddress";
import Pair from "./Pair";
import {
  endpoint,
  key,
  type Binding,
  type Candidate,
  type Registry,
  type Target,
} from "./target-model";

export default function ConsoleSetup({
  slot,
  onClose,
  onSaved,
}: {
  slot?: string;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [registry, setRegistry] = useState<Registry | null>(null);
  const [inventory, setInventory] = useState<Candidate[]>([]);
  const [name, setName] = useState(""),
    [capture, setCapture] = useState<Binding>();
  const [hid, setHid] = useState<Binding>(),
    [step, setStep] = useState(0);
  const [error, setError] = useState(""),
    [saving, setSaving] = useState(false),
    [attempt, retry] = useState(0);
  const [newID] = useState(() => "host-" + crypto.randomUUID().slice(0, 8));
  useEffect(() => {
    const c = new AbortController();
    void Promise.all([
      fetchJSON<Registry>(endpoint, { signal: c.signal }),
      fetchJSON<Candidate[]>("/routerkvm/usb-inventory", { signal: c.signal }),
    ])
      .then(([r, i]) => {
        if (c.signal.aborted) return;
        const p = r.profiles.find(t => t.id === slot);
        if (slot && !p) throw Error("This console no longer exists. Return to the directory.");
        setRegistry(r);
        setInventory(i);
        setName(p?.name === "Default target" ? "" : (p?.name ?? ""));
        setCapture(p?.monitors.find(m => m.id === "primary")?.capture);
        setHid(p?.hid);
        setError("");
      })
      .catch(e => {
        if (!c.signal.aborted) setError(e.message);
      });
    return () => c.abort();
  }, [slot, attempt]);
  const original = registry?.profiles.find(p => p.id === slot);
  const parked = original && registry?.profiles.find(p => p.replaces === original.id);
  const [removing, setRemoving] = useState(false);
  async function removeOrRestore() {
    if (!registry || !original || saving) return;
    setSaving(true);
    setRemoving(false);
    setError("");
    try {
      const rm = parked ? parked.id : original.id;
      const saved = await fetchJSON<Registry>(endpoint, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ ...registry, profiles: registry.profiles.filter(p => p.id !== rm) }),
      });
      if (saved.profiles.some(p => p.id === rm)) throw Error("The changes were not applied.");
      if (parked) onSaved(original.id);
      else onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : "The console could not be updated.");
    } finally {
      setSaving(false);
    }
  }
  const taken = (b: Binding) =>
    registry?.profiles.some(t => {
      if (t.temporary || t.id === slot) return false;
      return (t.hid && key(t.hid) === key(b)) || t.monitors.some(m => key(m.capture) === key(b));
    }) || original?.monitors.some(m => m.id !== "primary" && key(m.capture) === key(b));
  const usable = inventory.filter(b => !taken(b));
  async function save() {
    if (!registry || saving || !name.trim()) return;
    setSaving(true);
    setError("");
    try {
      const t: Target = original ? { ...original } : { id: newID, name: "", monitors: [] };
      t.name = name.trim();
      t.hid = hid;
      t.monitors = t.monitors.filter(m => m.id !== "primary");
      if (capture)
        t.monitors.unshift({
          id: "primary",
          name: original?.monitors.find(m => m.id === "primary")?.name || "Monitor 1",
          capture,
        });
      if (
        key(original?.hid) !== key(hid) ||
        key(original?.monitors.find(m => m.id === "primary")?.capture) !== key(capture)
      )
        t.singleScreenPointer = false;
      const profiles = original
        ? registry.profiles.map(p => (p.id === original.id ? t : p))
        : [...registry.profiles, t];
      const saved = await fetchJSON<Registry>(endpoint, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ ...registry, profiles }),
      });
      if (!saved.profiles.some(p => p.id === t.id))
        throw Error("The new console was not returned by the manager.");
      onSaved(t.id);
    } catch (e) {
      setError(e instanceof Error ? e.message : "The console could not be saved.");
    } finally {
      setSaving(false);
    }
  }
  return (
    <FlowPage
      title={
        step === 0
          ? original
            ? "Set up your KVM"
            : "Add a KVM"
          : step === 1
            ? "Pair its USB ports"
            : "Review this KVM"
      }
      description={
        step === 0
          ? "Give the console a name you will recognize in your router’s client list."
          : step === 1
            ? "Choose the connections for this computer. You can also pair them later."
            : "Check the identity and connections before saving."
      }
      step={{ current: step, total: 3 }}
    >
      {error && (
        <InlineError text={error} onRetry={!registry ? () => retry(x => x + 1) : undefined} />
      )}
      {step === 0 ? (
        <InputFieldWithLabel
          label="KVM name"
          placeholder="e.g. Studio PC"
          maxLength={80}
          value={name}
          onChange={e => setName(e.target.value)}
        />
      ) : step === 1 ? (
        <SettingsSection
          title="Physical connections"
          footer="Each computer has its own address. Add a second monitor for the same computer in its console settings."
        >
          <SettingsItem title="HDMI capture">
            <Pair
              label="HDMI capture"
              kind="capture"
              inventory={usable}
              value={capture}
              onChange={setCapture}
            />
          </SettingsItem>
          <SettingsItem title="Keyboard and mouse bridge">
            <Pair
              label="Keyboard and mouse bridge"
              kind="serial-candidate"
              inventory={usable}
              value={hid}
              onChange={setHid}
            />
          </SettingsItem>
        </SettingsSection>
      ) : (
        <SettingsSection title={name.trim()}>
          <SettingsItem
            title="Dedicated address"
            description={
              original
                ? "Keep the current address and permanent MAC"
                : "Automatic (DHCP), with a permanent MAC for router reservations"
            }
          />
          <SettingsItem title="HDMI capture" description={capture?.path || "Not paired yet"} />
          <SettingsItem
            title="Keyboard and mouse bridge"
            description={hid?.path || "Not paired yet"}
          />
        </SettingsSection>
      )}
      <p className="text-sm text-ink-subtle">
        {original
          ? "Existing address, identity and grants are preserved. For a different owner or trust boundary, retire this KVM and create another."
          : "A new KVM requests an address using DHCP. You can reserve its permanent MAC in your router or set a static IP in Network."}
      </p>
      <div className="flex flex-wrap gap-2">
        <Button
          size="SM"
          theme="primary"
          text={step < 2 ? "Continue" : original ? "Save console" : "Add console"}
          disabled={!registry || !name.trim() || !!parked || saving}
          loading={saving}
          onClick={() => (step < 2 ? setStep(step + 1) : void save())}
        />
        <Button
          size="SM"
          theme="light"
          text={step === 0 ? "Cancel" : "Back"}
          disabled={saving}
          onClick={() => (step === 0 ? onClose() : setStep(step - 1))}
        />
      </div>
      {original && step === 0 && (
        <SettingsSection title={parked ? "Restore saved pairing" : "Remove console"}>
          <SettingsItem
            title={parked ? "Temporary replacement is active" : "Remove this KVM"}
            description={
              parked
                ? "Restore the saved USB ports before editing this console."
                : "Remove this KVM and permanently retire its identity. The manager and the connected computer remain available."
            }
            action={
              <Button
                size="SM"
                theme={parked ? "light" : "danger"}
                text={parked ? "Restore pairing" : "Remove KVM"}
                onClick={() => setRemoving(true)}
                disabled={saving}
              />
            }
          />
        </SettingsSection>
      )}
      <ConfirmDialog
        open={removing}
        onClose={() => setRemoving(false)}
        title={parked ? "Restore saved USB pairing?" : "Remove this KVM?"}
        description={
          parked
            ? "The temporary replacement will be removed. The saved computer and its identity will remain."
            : "This permanently retires the KVM identity, releases its address and removes its console access. A replacement gets a new identity, even with the same name. The connected computer is not changed."
        }
        variant="warning"
        confirmText={parked ? "Restore pairing" : "Remove KVM"}
        onConfirm={() => void removeOrRestore()}
      />
    </FlowPage>
  );
}
