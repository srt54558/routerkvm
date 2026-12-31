import { Button } from "@components/Button";
import { Checkbox } from "@components/Checkbox";
import InputField from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

import type { MqttExtras, MqttFeatures } from "./mqttAdapter";
import { useTargetChoices } from "./useTargetChoices";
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
function TargetEntities({
  features,
  change,
  profiles,
}: {
  features: MqttFeatures;
  change: (f: MqttFeatures) => void;
  profiles: ReturnType<typeof useTargetChoices>;
}) {
  const slots = profiles.map(t => ({ value: t.id, label: t.name }));
  const chosen = profiles.find(t => t.id === features.target);
  const monitors = (chosen?.monitors || []).map(m => ({ value: m.id, label: m.name }));
  if (!slots.some(o => o.value === features.target))
    slots.unshift({ value: features.target, label: features.target || "Choose a target" });
  if (!monitors.some(o => o.value === features.monitor))
    monitors.unshift({ value: features.monitor, label: features.monitor || "Choose a monitor" });
  return (
    <>
      <SettingsItem title="Target slot">
        <Select
          size="SM"
          aria-label="Target slot"
          value={features.target}
          options={slots}
          onChange={id =>
            change({
              ...features,
              target: id,
              monitor: profiles.find(t => t.id === id)?.monitors[0]?.id || "primary",
            })
          }
        />
      </SettingsItem>
      <SettingsItem title="Monitor ID">
        <Select
          size="SM"
          aria-label="Monitor ID"
          value={features.monitor}
          options={monitors}
          onChange={monitor => change({ ...features, monitor })}
        />
      </SettingsItem>
      {entities.map(([k, label, description]) => (
        <SettingsItem key={k} title={label} description={description}>
          <Checkbox
            checked={!!features[k]}
            onChange={e => change({ ...features, [k]: e.target.checked })}
          />
        </SettingsItem>
      ))}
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
  const extras = value.additional_targets ?? [];
  const profiles = useTargetChoices();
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
      <SettingsSection
        title="Primary target"
        footer="Commands and image sharing require a verified TLS broker with dedicated credentials."
      >
        <TargetEntities
          profiles={profiles}
          features={value}
          change={f => change({ ...value, ...f })}
        />
      </SettingsSection>
      {extras.map((f, i) => (
        <SettingsSection
          title={"Additional target " + (i + 1)}
          key={i}
          action={{
            text: "Remove",
            onClick: () =>
              change({ ...value, additional_targets: extras.filter((_, idx) => idx !== i) }),
          }}
        >
          <TargetEntities
            profiles={profiles}
            features={f}
            change={v =>
              change({ ...value, additional_targets: extras.map((x, idx) => (idx === i ? v : x)) })
            }
          />
        </SettingsSection>
      ))}
      <Button
        size="SM"
        theme="light"
        disabled={extras.length >= 7}
        text="Add another target"
        onClick={() =>
          change({ ...value, additional_targets: [...extras, { target: "", monitor: "primary" }] })
        }
      />
    </>
  );
}
