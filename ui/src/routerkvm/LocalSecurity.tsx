import { useCallback, useEffect, useState } from "react";

import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { CopyField } from "@components/CopyField";
import { InlineError } from "@components/InlineError";
import { InputFieldWithLabel } from "@components/InputField";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

import { securityRpc, errorMessage } from "./securityRpc";

type Enrollment = { secret: string; qrPath: string };

export function SecondFactorSettings() {
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [enrollment, setEnrollment] = useState<Enrollment | null>(null);
  const [recovery, setRecovery] = useState<string[]>([]);
  const [error, setError] = useState("");
  const refresh = useCallback(async () => {
    try {
      setError("");
      setEnabled((await securityRpc<{ enabled: boolean }>("getSecondFactor")).enabled);
    } catch (e) {
      setError(errorMessage(e));
    }
  }, []);
  useEffect(() => {
    void refresh();
  }, [refresh]);
  const close = () => {
    if (busy) return;
    setOpen(false);
    setPassword("");
    setCode("");
    setError("");
    setEnrollment(null);
  };
  async function submit() {
    if (busy || enabled === null) return;
    if (!enrollment && !password) {
      setError("Enter your current password.");
      return;
    }
    if ((enabled || enrollment) && !code.trim()) {
      setError("Enter your code.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      if (enabled) {
        await securityRpc("disableSecondFactor", { password, code });
        setEnabled(false);
        setOpen(false);
        setRecovery([]);
      } else if (enrollment) {
        const { recoveryCodes } = await securityRpc<{ recoveryCodes: string[] }>(
          "confirmSecondFactor",
          { code },
        );
        setEnabled(true);
        setEnrollment(null);
        setOpen(false);
        setRecovery(recoveryCodes);
      } else {
        setEnrollment(await securityRpc<Enrollment>("beginSecondFactor", { password }));
      }
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setPassword("");
      setCode("");
      setBusy(false);
    }
  }
  return (
    <>
      <SettingsSection title="Two-factor authentication">
        <SettingsItem
          title="Authenticator app"
          description="Require a code whenever the installation owner signs in to the manager or a KVM."
          badge={enabled === null ? undefined : enabled ? "On" : "Off"}
          badgeTheme={enabled ? "success" : "neutral"}
          action={
            <Button
              size="SM"
              theme="light"
              disabled={enabled === null}
              text={enabled ? "Turn off" : "Set up"}
              aria-label={enabled ? "Turn off authenticator" : "Set up authenticator"}
              onClick={() => setOpen(true)}
            />
          }
        />
        {!open && error && <InlineError text={error} onRetry={() => void refresh()} />}
      </SettingsSection>
      <ConfirmDialog
        open={open}
        onClose={close}
        variant={enabled ? "danger" : "info"}
        wide
        title={
          enabled
            ? "Turn off two-factor authentication?"
            : enrollment
              ? "Scan with your authenticator"
              : "Set up two-factor authentication"
        }
        description={
          enabled
            ? "Confirm your password and a current authenticator or recovery code."
            : enrollment
              ? "Scan this code, then enter the six-digit code from your app within five minutes."
              : "Confirm your password to pair an authenticator app with this router."
        }
        isConfirming={busy}
        confirmText={enabled ? "Turn off" : enrollment ? "Verify and enable" : "Continue"}
        onConfirm={() => void submit()}
      >
        {enrollment ? (
          <>
            <div className="flex justify-center">
              <svg
                role="img"
                aria-label="Authenticator setup QR code"
                width="172"
                height="172"
                viewBox="-12 -12 256 256"
                className="rounded-lg bg-white"
              >
                <path d={enrollment.qrPath} fill="black" />
              </svg>
            </div>
            <p>Can’t scan the code? Enter this key manually:</p>
            <CopyField value={enrollment.secret} />
          </>
        ) : (
          <InputFieldWithLabel
            label="Current password"
            autoFocus
            autoComplete="current-password"
            type="password"
            value={password}
            onChange={e => setPassword(e.target.value)}
          />
        )}
        {(enabled || enrollment) && (
          <InputFieldWithLabel
            label={enabled ? "Authenticator or recovery code" : "Authenticator code"}
            inputMode={enabled ? "text" : "numeric"}
            autoComplete="one-time-code"
            value={code}
            onChange={e => setCode(e.target.value)}
          />
        )}
        {error && <InlineError text={error} />}
      </ConfirmDialog>
      <ConfirmDialog
        open={recovery.length > 0}
        onClose={() => {}}
        onConfirm={() => setRecovery([])}
        cancelText={null}
        confirmText="I saved the codes"
        title="Save your recovery codes"
        description="Keep these somewhere safe. Each code works once if you lose access to your authenticator."
      >
        <ul className="grid grid-cols-2 gap-2 rounded-lg bg-surface p-3 font-mono text-sm text-ink select-all">
          {recovery.map(item => (
            <li key={item}>{item}</li>
          ))}
        </ul>
      </ConfirmDialog>
    </>
  );
}
