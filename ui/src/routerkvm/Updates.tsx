import { useState } from "react";

import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { SettingsItem } from "@components/SettingsItem";

export function Updates() {
  const [version, setVersion] = useState("");
  const [message, setMessage] = useState("Check GitHub Releases for a newer RouterKVM package.");
  const [busy, setBusy] = useState(false);

  const [confirming, setConfirming] = useState(false);

  async function run() {
    setBusy(true);
    setMessage(
      version ? "Installing and waiting for RouterKVM to restart…" : "Checking GitHub Releases…",
    );
    try {
      const r = await fetch("/routerkvm/updates", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: version ? "install" : "check", version }),
      });
      if (!r.ok) throw Error();
      const result = await r.json();
      if (!version) {
        setVersion(result.available ? result.version : "");
        setMessage(
          result.available
            ? `RouterKVM ${result.version} is available.`
            : "RouterKVM is up to date.",
        );
        return;
      }
      for (let i = 0; i < 75; i++) {
        await new Promise(resolve => setTimeout(resolve, 2000));
        try {
          const status = await fetch("/flint/platform", {
            cache: "no-store",
            signal: AbortSignal.timeout(3000),
          });
          if (status.status === 401 || (await status.json()).appVersion === version) {
            window.location.reload();
            return;
          }
        } catch {
          /* The service may be restarting. */
        }
      }
      throw Error();
    } catch {
      setMessage(
        version
          ? "Update could not be confirmed. Check the installed version."
          : "Could not check GitHub for a compatible release. Try again.",
      );
      setVersion("");
    } finally {
      setBusy(false);
    }
  }

  const label = version ? "Install update" : "Check for updates";
  return (
    <>
      <SettingsItem title="RouterKVM updates" description={message}>
        <Button
          size="SM"
          theme="light"
          type="button"
          disabled={busy}
          loading={busy}
          onClick={() => (version ? setConfirming(true) : void run())}
          aria-label={label}
          text={label}
        />
      </SettingsItem>
      <ConfirmDialog
        open={confirming}
        onClose={() => setConfirming(false)}
        title={"Install RouterKVM " + version + "?"}
        description="Only RouterKVM restarts. Your router stays online and its firmware is unchanged."
        confirmText="Install update"
        onConfirm={() => {
          setConfirming(false);
          void run();
        }}
      />
    </>
  );
}
