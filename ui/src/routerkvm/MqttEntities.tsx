import { useState, useEffect } from "react";

import { Button } from "@components/Button";
import { Checkbox } from "@components/Checkbox";
import { InlineError } from "@components/InlineError";
import InputField from "@components/InputField";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";

import { fetchJSON } from "./ConsoleAddress";
import type { MqttExtras, MqttFeatures } from "./mqttAdapter";
import { errorMessage } from "./securityRpc";
import { currentTarget } from "./target-selection";
const entities = [
  [
    "camera",
    "Camera preview",
    "Publish HDMI previews to this broker at up to one frame per second.",
  ],
  ["snapshot_button", "Screenshot button", "Allow Home Assistant to request a still frame."],
  ["wake_button", "Wake-on-LAN button", "Send a wake packet only to the target's configured MAC."],
  [
    "mode_selectors",
    "Capture mode selectors",
    "Allow Home Assistant to change resolution and frame rate.",
  ],
  [
    "alerts",
    "Stream alerts",
    "Publish redacted OCR and stalled-stream events. No recognized text is sent.",
  ],
] as const;
export function TargetEntities() {
  const { monitor } = currentTarget();
  const url = "/routerkvm/integrations/entities?" + new URLSearchParams({ monitor });
  const [features, setFeatures] = useState<Partial<MqttFeatures> | null>(null),
    [original, setOriginal] = useState(""),
    [ready, setReady] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [attempt, retry] = useState(0);
  useEffect(() => {
    const c = new AbortController();
    setFeatures(null);
    setError("");
    void fetchJSON<{ features: MqttFeatures; brokerReady: boolean }>(url, { signal: c.signal })
      .then(v => {
        if (!c.signal.aborted) {
          setFeatures(v.features);
          setOriginal(JSON.stringify(v.features));
          setReady(v.brokerReady);
        }
      })
      .catch(e => {
        if (!c.signal.aborted) setError(errorMessage(e));
      });
    return () => c.abort();
  }, [url, attempt]);
  const save = async () => {
    if (!features || busy) return;
    setBusy(true);
    setError("");
    try {
      await fetchJSON(url, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          features: Object.fromEntries(entities.map(([k]) => [k, !!features[k]])),
        }),
      });
      retry(v => v + 1);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <SettingsPageHeader
        title="Home Assistant"
        description={"Entities exposed for this KVM’s " + monitor + " monitor."}
      />
      <SettingsSection
        title="Entity permissions"
        footer={
          ready
            ? "The manager handles the shared broker connection."
            : "Set up the shared broker in Manager settings before using these entities."
        }
      >
        {!features && !error && <SettingsItem title="Loading permissions" loading />}
        {features &&
          entities.map(([k, label, description]) => (
            <SettingsItem key={k} title={label} description={description}>
              <Checkbox
                aria-label={label}
                checked={!!features[k]}
                disabled={busy}
                onChange={e => setFeatures({ ...features, [k]: e.target.checked })}
              />
            </SettingsItem>
          ))}
        {error && <InlineError text={error} onRetry={() => retry(v => v + 1)} />}
      </SettingsSection>
      <Button
        size="SM"
        theme="primary"
        text="Save permissions"
        loading={busy}
        disabled={!features || original === JSON.stringify(features)}
        onClick={() => void save()}
      />
    </>
  );
}
export default function MqttEntities({
  value,
  change,
}: {
  value: MqttExtras;
  change: (r: MqttExtras) => void;
}) {
  return (
    <>
      <SettingsSection title="Telemetry">
        <SettingsItem
          title="Publish interval"
          description="Seconds between sensor readings (5–300)."
        >
          <InputField
            size="SM"
            type="number"
            min={5}
            max={300}
            value={value.interval_seconds}
            onChange={e => change({ ...value, interval_seconds: Number(e.target.value) })}
          />
        </SettingsItem>
        <SettingsItem title="Discovery prefix">
          <InputField
            size="SM"
            value={value.ha_discovery_prefix}
            onChange={e => change({ ...value, ha_discovery_prefix: e.target.value })}
          />
        </SettingsItem>
      </SettingsSection>
      <SettingsSection>
        <SettingsItem
          title="Console entities"
          description="Choose camera, wake and capture controls in each KVM’s Home Assistant settings."
        />
      </SettingsSection>
    </>
  );
}
