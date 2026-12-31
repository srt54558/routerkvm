import { useEffect, useRef, useState } from "react";

import { Button } from "@components/Button";
import { Panel } from "@components/Card";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";

import { bootKey, cancelInputSequence } from "./hid-sequences";
import { useManualHID } from "./manual-hid";
export default function InputToolsPopover() {
  const { absolute, relative, state } = useManualHID();
  const [key, setKey] = useState("59"),
    [busy, setBusy] = useState(false),
    [notice, setNotice] = useState("");
  const running = useRef(false);
  useEffect(
    () => () => {
      if (running.current) cancelInputSequence();
    },
    [],
  );
  const repeat = async () => {
    if (running.current || state !== "control") return;
    running.current = true;
    setBusy(true);
    setNotice("Repeating boot key…");
    try {
      setNotice((await bootKey(Number(key))) ? "Finished" : "Stopped");
    } finally {
      running.current = false;
      setBusy(false);
    }
  };
  return (
    <Panel>
      <div className="space-y-4 p-4" data-stagger>
        <SettingsPageHeader
          title="Input tools"
          description="Shift + Esc releases control of this computer."
        />
        <SettingsSection>
          <SettingsItem
            size="SM"
            title="Relative pointer"
            description={
              absolute
                ? "Send movement instead of screen coordinates."
                : "Required until a single display is calibrated."
            }
          >
            <Switch
              disabled={!absolute}
              checked={!absolute || relative}
              onChange={e => useManualHID.setState({ relative: e.target.checked })}
            />
          </SettingsItem>
        </SettingsSection>
        <SettingsSection
          title="Boot menu"
          description="Repeat a key for up to 15 seconds. This does not restart the computer."
        >
          <SettingsItem
            size="SM"
            title="Boot key"
            action={
              <Select
                size="SM"
                aria-label="Boot key"
                value={key}
                disabled={busy}
                onChange={setKey}
                options={[
                  { value: "59", label: "F2" },
                  { value: "69", label: "F12" },
                  { value: "76", label: "Delete" },
                ]}
              />
            }
          />
        </SettingsSection>
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs text-ink-subtle" role="status">
            {notice}
          </span>
          <Button
            size="SM"
            theme={busy ? "lightDanger" : "light"}
            text={busy ? "Stop repeating" : "Repeat boot key"}
            onClick={() => (busy ? cancelInputSequence() : void repeat())}
          />
        </div>
      </div>
    </Panel>
  );
}
