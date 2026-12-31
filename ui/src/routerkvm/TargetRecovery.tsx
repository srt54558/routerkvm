import { useEffect, useState } from "react";

import notifications from "@/notifications";
import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { InlineError } from "@components/InlineError";
import InputField from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";

import { currentTarget } from "./target-selection";
import { useTargetChoices } from "./useTargetChoices";

type Config = {
  enabled: boolean;
  kind: string;
  endpoint: string;
  entity: string;
  token: string;
  topic: string;
};
type Challenge = { action: string; challenge: string; confirm: string; slot: string };
const blank: Config = {
  enabled: false,
  kind: "homeassistant",
  endpoint: "",
  entity: "",
  token: "",
  topic: "",
};
const kinds = [
  { value: "homeassistant", label: "Home Assistant switch" },
  { value: "https", label: "HTTPS endpoint" },
  { value: "mqtt", label: "MQTT topic" },
];
async function ensure(reply: Response) {
  if (!reply.ok) throw Error((await reply.text()).slice(0, 200) || "Request failed");
  return reply;
}

export function TargetRecovery() {
  const [slot, choose] = useState(() => currentTarget().slot);
  const profiles = useTargetChoices();
  const [config, set] = useState<Config>(blank),
    [busy, wait] = useState(false),
    [error, note] = useState(""),
    [presence, seen] = useState("unknown"),
    [chain, setChain] = useState(""),
    [hasToken, remember] = useState(false),
    [pending, setPending] = useState(""),
    [mapping, setMapping] = useState(false),
    [confirm, ask] = useState<Challenge | null>(null),
    [typed, type] = useState(""),
    [loaded, ready] = useState(false),
    [savedConfig, setSavedConfig] = useState<Config | null>(null);
  const url = (op: string) =>
    "/routerkvm/integrations/" + op + "?target=" + encodeURIComponent(slot);
  const post = (op: string, body: unknown) =>
    fetch(url(op), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }).then(ensure);
  useEffect(() => {
    let alive = true;
    const c = new AbortController();
    const base = "/routerkvm/integrations/";
    const read = (op: string) =>
      fetch(base + op + "?target=" + encodeURIComponent(slot), {
        cache: "no-store",
        signal: c.signal,
      })
        .then(ensure)
        .then(r => r.json());
    ready(false);
    ask(null);
    type("");
    setMapping(false);
    set(blank);
    setSavedConfig(null);
    remember(false);
    setPending("");
    setChain("");
    note("");
    seen("unknown");
    const check = () =>
      read("presence")
        .then(d => {
          if (alive) seen(d.state || "unknown");
        })
        .catch(() => {
          if (alive) seen("unknown");
        });
    void check();
    const t = setInterval(check, 10000);
    void read("power/config")
      .then(d => {
        if (!alive) return;
        const cfg = { ...blank, ...d.config, token: "" };
        set(cfg);
        setSavedConfig(cfg);
        remember(!!d.hasToken);
        ready(true);
        if (d.pendingAgentRequest)
          setPending(
            "An agent requested power " +
              d.pendingAgentRequest.action +
              ". No power command has been sent.",
          );
      })
      .catch(e => {
        if (alive) note(e.message);
      });
    return () => {
      alive = false;
      c.abort();
      clearInterval(t);
    };
  }, [slot]);
  async function perform(f: () => Promise<void>) {
    wait(true);
    note("");
    try {
      await f();
    } catch (e) {
      note(e instanceof Error ? e.message : "Request failed");
    } finally {
      wait(false);
    }
  }
  const dirty = JSON.stringify(config) !== JSON.stringify(savedConfig);
  const field = (k: keyof Config, label: string, secret = false) => (
    <SettingsItem
      key={k}
      title={label}
      description={secret && hasToken ? "Leave blank to keep the saved token." : undefined}
    >
      <div className="w-56 max-w-full">
        <InputField
          size="SM"
          type={secret ? "password" : "text"}
          autoComplete="off"
          disabled={busy}
          value={String(config[k])}
          onChange={e => set({ ...config, [k]: e.target.value })}
        />
      </div>
    </SettingsItem>
  );
  const selectOptions = profiles.map(p => ({ value: p.id, label: p.name }));
  if (!selectOptions.some(o => o.value === slot)) selectOptions.push({ value: slot, label: slot });
  return (
    <>
      <SettingsSection title="Recovery target">
        <SettingsItem
          title="Computer"
          description="Recovery actions apply only to the selected target."
        >
          <Select
            size="SM"
            value={slot}
            options={selectOptions}
            disabled={busy || !!confirm || mapping}
            onChange={choose}
          />
        </SettingsItem>
        <SettingsItem
          title="Network presence"
          description={
            presence === "online"
              ? "Recent evidence from the router."
              : "No recent evidence is not proof the computer is off."
          }
          badge={presence}
          status={presence === "online" ? "ok" : "attention"}
          action={
            presence !== "online" && (
              <Button
                size="SM"
                theme="light"
                disabled={busy}
                text="Wake target"
                onClick={() =>
                  void perform(async () => {
                    await post("wake", {});
                    notifications.success("Wake packet submitted");
                  })
                }
              />
            )
          }
        />
      </SettingsSection>
      {error && <InlineError text={error} />}
      <SettingsSection
        title="External power"
        footer="Use a switch dedicated to this computer. Never select the router's own power supply."
      >
        <SettingsItem
          title="Power switch"
          description="Send on or off commands through your configured integration."
        >
          <Switch
            disabled={!loaded || busy}
            checked={config.enabled}
            onChange={e => set({ ...config, enabled: e.target.checked })}
          />
        </SettingsItem>
        {config.enabled && (
          <>
            <SettingsItem title="Integration">
              <Select
                size="SM"
                value={config.kind}
                options={kinds}
                disabled={busy}
                onChange={kind => set({ ...blank, kind, enabled: true })}
              />
            </SettingsItem>
            {config.kind === "mqtt" ? (
              field("topic", "Action topic")
            ) : (
              <>
                {field("endpoint", "HTTPS endpoint")}
                {config.kind === "homeassistant" && field("entity", "Switch entity")}
                {field("token", "Access token", true)}
              </>
            )}
          </>
        )}
        {dirty && loaded && (
          <div>
            <Button
              size="SM"
              theme="primary"
              text="Save mapping"
              disabled={busy}
              onClick={() => setMapping(true)}
            />
          </div>
        )}
        {savedConfig?.enabled && !dirty && (
          <SettingsItem
            title="Switch power"
            description={pending || "You'll confirm the target before a command is sent."}
            action={
              <div className="flex flex-wrap gap-2">
                {["on", "off"].map(action => (
                  <Button
                    size="SM"
                    theme="light"
                    disabled={busy}
                    key={action}
                    text={"Power " + action + "…"}
                    onClick={() =>
                      void perform(async () => {
                        const v = await (await post("power/prepare", { action })).json();
                        type("");
                        ask({ action, challenge: v.challenge, confirm: v.confirm, slot });
                      })
                    }
                  />
                ))}
              </div>
            }
          />
        )}
      </SettingsSection>
      <SettingsSection
        title="Network boot"
        footer="Downloads a chain file only. It doesn't boot the computer or change DHCP or TFTP."
      >
        <SettingsItem title="iPXE chain URL" description="Use a trusted HTTPS server on your LAN.">
          <div className="w-60 max-w-full">
            <InputField
              size="SM"
              type="url"
              disabled={busy}
              value={chain}
              onChange={e => setChain(e.target.value)}
              placeholder="https://192.168.1.5/rescue.ipxe"
            />
          </div>
        </SettingsItem>
        <div>
          <Button
            size="SM"
            theme="light"
            disabled={busy || !chain}
            text="Download chain file"
            onClick={() =>
              void perform(async () => {
                const r = await ensure(
                  await fetch(url("pxe") + "&chain=" + encodeURIComponent(chain), {
                    method: "POST",
                  }),
                );
                const u = URL.createObjectURL(await r.blob()),
                  a = document.createElement("a");
                a.href = u;
                a.download = slot + ".ipxe";
                a.click();
                setTimeout(() => URL.revokeObjectURL(u), 5000);
              })
            }
          />
        </div>
      </SettingsSection>
      <ConfirmDialog
        open={mapping}
        onClose={() => setMapping(false)}
        title="Save power mapping?"
        description={
          "Confirm that this switch controls " +
          slot +
          ", not the router. Saving won't send a power command."
        }
        confirmText="Save mapping"
        onConfirm={() => {
          setMapping(false);
          void perform(async () => {
            await post("power/config", {
              config,
              keepToken: hasToken && !config.token && config.kind !== "mqtt",
              confirmTarget: slot,
            });
            remember(!!config.token || (hasToken && config.kind !== "mqtt"));
            const clean = { ...config, token: "" };
            set(clean);
            setSavedConfig(clean);
            notifications.success("Power mapping saved");
          });
        }}
      />
      <ConfirmDialog
        open={!!confirm}
        onClose={() => {
          ask(null);
          type("");
        }}
        variant="danger"
        title={"Power " + (confirm?.action ?? "") + " target?"}
        description={
          "This operates the external switch for " +
          slot +
          ". Power off can cause data loss. Type the confirmation exactly."
        }
        confirmText="Send power command"
        onConfirm={() => {
          if (!confirm || confirm.slot !== slot || typed !== confirm.confirm) {
            note("Confirmation did not match. No command sent.");
            return;
          }
          const v = confirm;
          ask(null);
          type("");
          void perform(async () => {
            await post("power/execute", {
              action: v.action,
              challenge: v.challenge,
              confirm: typed,
            });
            notifications.success("Command submitted; physical power state is unverified.");
            setPending("");
          });
        }}
      >
        {confirm && (
          <>
            <p className="font-mono">{confirm.confirm}</p>
            <InputField
              aria-label="Power confirmation"
              size="SM"
              value={typed}
              onChange={e => type(e.target.value)}
            />
            {typed && typed !== confirm.confirm && (
              <InlineError text="Enter the displayed phrase exactly." />
            )}
          </>
        )}
      </ConfirmDialog>
    </>
  );
}
