import { useEffect, useState } from "react";

import notifications from "@/notifications";
import { Button } from "@components/Button";
import { Panel } from "@components/Card";
import { InlineError } from "@components/InlineError";
import { usePopoverClose } from "@components/Popover";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { m } from "@localizations/messages.js";

import type { PresenceSnapshot } from "./useTargetPresence";

function targetName(value: unknown, slot: string): string | null {
  if (!value || typeof value !== "object") return null;
  const profiles = (value as { profiles?: unknown }).profiles;
  if (!Array.isArray(profiles)) return null;
  const match = profiles.find(
    profile => profile && typeof profile === "object" && (profile as { id?: unknown }).id === slot,
  ) as { name?: unknown } | undefined;
  return match && typeof match.name === "string" && match.name.trim() ? match.name.trim() : null;
}

function wakeErrorMessage(error: unknown) {
  if (
    error instanceof Error &&
    error.message &&
    !/^(Failed to fetch|Load failed|NetworkError)/i.test(error.message)
  ) {
    return error.message;
  }
  return "Wake request failed. Check the connection and try again.";
}

export default function TargetWakeOnLan({
  targetSlot,
  presence,
  onRefresh,
}: {
  targetSlot: string;
  presence: PresenceSnapshot;
  onRefresh?: () => void;
}) {
  const close = usePopoverClose();
  const [name, setName] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [wakeError, setWakeError] = useState<string | null>(null);

  useEffect(() => {
    setName(null);
    setBusy(false);
    setWakeError(null);
  }, [targetSlot]);

  useEffect(() => {
    if (!targetSlot) return;
    const controller = new AbortController();
    let active = true;
    void fetch("/routerkvm/targets", { signal: controller.signal, cache: "no-store" })
      .then(async response => (response.ok ? response.json() : null))
      .then(value => {
        if (active) setName(targetName(value, targetSlot));
      })
      .catch(() => {});
    return () => {
      active = false;
      controller.abort();
    };
  }, [targetSlot]);

  async function wake() {
    if (!targetSlot || busy) return;
    setBusy(true);
    setWakeError(null);
    try {
      const response = await fetch(
        "/routerkvm/integrations/wake?target=" + encodeURIComponent(targetSlot),
        { method: "POST" },
      );
      if (!response.ok) {
        const detail = (await response.text()).trim().slice(0, 200);
        throw new Error(detail || m.wake_on_lan_failed_send_magic());
      }
      notifications.success(m.wake_on_lan_magic_sent_success());
      onRefresh?.();
      close();
    } catch (error) {
      setWakeError(wakeErrorMessage(error));
    } finally {
      setBusy(false);
    }
  }

  const targetLabel = name ?? (targetSlot || "No target selected");
  const stateLabel =
    presence.status === "ready" && presence.state === "unknown"
      ? "Unknown"
      : presence.status === "ready" && presence.state === "offline"
        ? "Offline"
        : presence.status === "ready" && presence.state
          ? presence.state.charAt(0).toUpperCase() + presence.state.slice(1)
          : "Unknown";

  return (
    <Panel>
      <div data-stagger className="space-y-4 p-4">
        <SettingsPageHeader
          title={m.wake_on_lan()}
          description="Wake the computer you are currently viewing."
        />

        <div className="rounded-xl bg-surface px-4 py-3">
          <p className="text-[11px] leading-4 font-medium tracking-wide text-ink-subtle uppercase">
            Current computer
          </p>
          <p
            data-testid="wake-target-name"
            className="truncate text-[13px] leading-5 font-medium text-ink"
          >
            {targetLabel}
          </p>
          {name && targetSlot && (
            <p className="truncate text-[12px] leading-[18px] text-ink-subtle">{targetSlot}</p>
          )}
        </div>

        {!targetSlot ? (
          <InlineError text="No target selected." />
        ) : presence.status === "idle" || presence.status === "loading" ? (
          <p role="status" className="text-[13px] leading-5 text-ink-subtle">
            Checking presence…
          </p>
        ) : presence.status === "error" ? (
          <InlineError text={presence.message} onRetry={onRefresh} />
        ) : !presence.configured ? (
          <div className="space-y-1 rounded-xl bg-surface px-4 py-3">
            <p role="status" className="text-[13px] leading-5 font-medium text-ink">
              Not configured
            </p>
            <p className="text-[12.5px] leading-[18px] text-ink-muted">
              Wake-on-LAN is not set up for this computer. Add a Wake-on-LAN MAC in Settings →
              Targets → Profile to check presence and enable wake.
            </p>
          </div>
        ) : presence.state === "online" ? (
          <div className="space-y-1 rounded-xl bg-surface px-4 py-3">
            <p
              role="status"
              className="flex items-center gap-x-2 text-[13px] leading-5 font-medium text-ink"
            >
              <span aria-hidden className="size-2 rounded-full bg-green-600" />
              Online
            </p>
            <p className="text-[12.5px] leading-[18px] text-ink-muted">
              This computer is reported online. No wake packet is needed while it is online.
            </p>
          </div>
        ) : (
          <div className="space-y-3">
            <div className="space-y-1 rounded-xl bg-surface px-4 py-3">
              <p role="status" className="text-[13px] leading-5 font-medium text-ink">
                {stateLabel}
              </p>
              <p className="text-[12.5px] leading-[18px] text-ink-muted">
                {presence.state === "unknown"
                  ? "Presence is unknown. No recent evidence is not proof this computer is off."
                  : `Presence is ${stateLabel.toLowerCase()}. You can send a wake packet to this computer.`}
              </p>
            </div>
            <div className="flex justify-end">
              <Button
                size="SM"
                theme="primary"
                text={m.wake_on_lan_device_list_wake()}
                loading={busy}
                disabled={busy}
                onClick={() => void wake()}
              />
            </div>
            {wakeError && <InlineError text={wakeError} />}
          </div>
        )}
      </div>
    </Panel>
  );
}
