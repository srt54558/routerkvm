import { ArrowSquareOutIcon } from "@phosphor-icons/react/ArrowSquareOut";
import { useCallback, useEffect, useState } from "react";

import { Button, LinkButton } from "@components/Button";
import { FlowPage } from "@components/FlowPage";
import { InlineError } from "@components/InlineError";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { useLocalAuthModalStore } from "@hooks/stores";
import { LocalAuthFlow } from "@routes/devices.$id.settings.access.local-auth";

import { RouterBrand } from "./Brand";
import ConsoleAddress, { fetchJSON, ipv4 } from "./ConsoleAddress";
import { useConsoleScope } from "./ConsoleScope";
import ConsoleSetup from "./ConsoleSetup";
import TargetSettings from "./TargetSettings";

type Target = {
  slot: string;
  name: string;
  mac: string;
  ip: string;
  fingerprint: string;
  monitorCount?: number;
};
const setupKey = "routerkvm-continue-owner-setup";

// A same-origin navigation keeps the short-lived handoff ticket out of React,
// URLs and storage. Direct HTTPS sign-in remains available without a handoff.
function OpenSession({ target }: { target: Target }) {
  return (
    <form action="/routerkvm/open-console" method="post">
      <input type="hidden" name="slot" value={target.slot} />
      <Button
        size="SM"
        theme="primary"
        type="submit"
        text="Open signed in"
        aria-label={"Open signed in to " + target.name}
      />
    </form>
  );
}

function OwnerSetup() {
  const setView = useLocalAuthModalStore(s => s.setModalView);
  useEffect(() => {
    try {
      sessionStorage.setItem(setupKey, "1");
    } catch {
      /* Optional convenience on next sign-in. */
    }
    setView("updatePassword");
  }, [setView]);
  return (
    <FlowPage
      title="Secure your manager"
      description="Replace the first-login password with a password you control. Then sign in to name and pair your first KVM."
    >
      <LocalAuthFlow onClose={() => window.location.assign("/")} />
    </FlowPage>
  );
}

export default function TargetDirectory({ onboarding = false }: { onboarding?: boolean }) {
  const scope = useConsoleScope();
  const [editor, setEditor] = useState<string | null>(null);
  const [targets, setTargets] = useState<Target[] | null>(null);
  const [error, setError] = useState(""),
    [manage, setManage] = useState<string | null>(null);
  const [setup, setSetup] = useState<string | null>(() => {
    try {
      return !onboarding && sessionStorage.getItem(setupKey) === "1" ? "default" : null;
    } catch {
      return null;
    }
  });
  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const t = await fetchJSON<Target[]>("/routerkvm/consoles", { signal });
      if (!signal?.aborted) {
        setTargets(t);
        setError("");
      }
    } catch (e) {
      if (!signal?.aborted) setError(e instanceof Error ? e.message : "Could not load consoles.");
    }
  }, []);
  useEffect(() => {
    if (onboarding || setup !== null) return;
    const c = new AbortController();
    void load(c.signal);
    const timer = window.setInterval(() => {
      if (!document.hidden) void load(c.signal);
    }, 5000);
    return () => {
      c.abort();
      clearInterval(timer);
    };
  }, [load, onboarding, setup]);
  const leaveSetup = () => {
    setSetup(null);
    try {
      sessionStorage.removeItem(setupKey);
    } catch {
      /* Browser storage disabled. */
    }
  };
  if (onboarding) return <OwnerSetup />;
  if (setup !== null)
    return (
      <ConsoleSetup
        slot={setup || undefined}
        onClose={leaveSetup}
        onSaved={id => {
          leaveSetup();
          setManage(id);
          void load();
        }}
      />
    );
  const selected = targets?.find(t => t.slot === manage);
  return (
    <main className="h-dvh overflow-y-auto bg-canvas text-ink">
      <header className="border-b border-line bg-column">
        <div className="mx-auto flex max-w-3xl items-center justify-between gap-2 px-5 py-4">
          <RouterBrand />
          <LinkButton size="SM" theme="light" to="/manager" text="Manager settings" />
        </div>
      </header>
      <div className="mx-auto max-w-3xl space-y-6 px-5 py-6">
        <SettingsPageHeader
          title={selected?.name || scope?.name || "RouterKVM Manager"}
          description={
            selected
              ? "Manage this KVM without opening its viewer."
              : "Your KVMs. Open a console at its own address or manage its connection here."
          }
          onBack={selected ? () => setManage(null) : undefined}
          action={
            !selected && (
              <Button size="SM" theme="primary" text="Add KVM" onClick={() => setSetup("")} />
            )
          }
        />
        {error && <InlineError text={error} onRetry={() => void load()} />}
        {targets === null && !error && (
          <p role="status" className="text-sm text-ink-subtle">
            Loading consoles…
          </p>
        )}
        {targets?.length === 0 && (
          <p role="status" className="text-sm text-ink-subtle">
            No KVMs have been set up yet.
          </p>
        )}
        {selected ? (
          <>
            <SettingsSection
              title="Computer"
              action={{
                text: editor === selected.slot ? "Close settings" : "KVM settings",
                onClick: () => setEditor(editor === selected.slot ? null : selected.slot),
              }}
            >
              <SettingsItem
                title={selected.name}
                description={selected.ip || "Waiting for a network address"}
                status={selected.ip ? "ok" : "attention"}
                action={
                  ipv4(selected.ip) !== undefined && (
                    <div className="flex flex-wrap gap-2">
                      <OpenSession target={selected} />
                      <LinkButton
                        size="SM"
                        theme="light"
                        text="Open directly"
                        target="_blank"
                        aria-label="Open directly in a new tab"
                        TrailingIcon={ArrowSquareOutIcon}
                        to={"https://" + selected.ip + "/"}
                      />
                    </div>
                  )
                }
              />
            </SettingsSection>
            {editor === selected.slot && (
              <TargetSettings key={selected.slot} managerSlot={selected.slot} />
            )}
            <ConsoleAddress key={selected.slot} slot={selected.slot} manager />
            <SettingsSection title="KVM lifecycle">
              <SettingsItem
                title="Restore or retire this KVM"
                description="Restore a temporary pairing or permanently retire this identity. The connected computer is not changed."
                action={
                  <Button
                    size="SM"
                    theme="light"
                    text="Manage identity"
                    onClick={() => setSetup(selected.slot)}
                  />
                }
              />
            </SettingsSection>
            {selected.fingerprint && (
              <SettingsSection
                title="HTTPS certificate"
                footer="On your first visit, open the console directly and compare its certificate fingerprint here. Use Open signed in for subsequent visits."
              >
                <SettingsItem
                  title="SHA-256"
                  description={<code className="text-xs break-all">{selected.fingerprint}</code>}
                />
                <a
                  className="block text-sm font-medium text-accent-ink hover:underline"
                  href={"/routerkvm/target-cert/" + encodeURIComponent(selected.slot) + ".crt"}
                  download
                >
                  Download certificate
                </a>
              </SettingsSection>
            )}
          </>
        ) : (
          !!targets?.length && (
            <SettingsSection>
              {targets.map(t => (
                <SettingsItem
                  key={t.slot}
                  title={t.name}
                  status={t.ip ? "ok" : "attention"}
                  description={[
                    t.ip || "Waiting for a network address",
                    t.monitorCount !== undefined
                      ? t.monitorCount + " " + (t.monitorCount === 1 ? "monitor" : "monitors")
                      : null,
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                  action={
                    <div className="flex flex-wrap gap-2">
                      <Button
                        size="SM"
                        theme="light"
                        text="Manage"
                        aria-label={"Manage " + t.name}
                        onClick={() => setManage(t.slot)}
                      />
                      {ipv4(t.ip) !== undefined && (
                        <LinkButton
                          size="SM"
                          theme="light"
                          text="Open"
                          aria-label={"Open " + t.name}
                          TrailingIcon={ArrowSquareOutIcon}
                          to={"https://" + t.ip + "/"}
                        />
                      )}
                    </div>
                  }
                />
              ))}
            </SettingsSection>
          )
        )}
      </div>
    </main>
  );
}
