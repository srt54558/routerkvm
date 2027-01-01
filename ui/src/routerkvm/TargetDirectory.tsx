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
import ConsoleSetup from "./ConsoleSetup";

type Target = { slot: string; name: string; mac: string; ip: string; fingerprint: string };
const setupKey = "routerkvm-continue-owner-setup";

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
        <div className="mx-auto max-w-3xl px-5 py-4">
          <RouterBrand />
        </div>
      </header>
      <div className="mx-auto max-w-3xl space-y-6 px-5 py-6">
        <SettingsPageHeader
          title={selected?.name || "Consoles"}
          description={
            selected
              ? "Manage this KVM without opening its viewer."
              : "Open a computer at its own LAN address, or manage its connection here."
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
              action={{ text: "Edit name & pairing", onClick: () => setSetup(selected.slot) }}
            >
              <SettingsItem
                title={selected.name}
                description={selected.ip || "Waiting for a network address"}
                status={selected.ip ? "ok" : "attention"}
                action={
                  ipv4(selected.ip) !== undefined && (
                    <LinkButton
                      size="SM"
                      theme="primary"
                      text="Open console"
                      to={"https://" + selected.ip + "/"}
                    />
                  )
                }
              />
            </SettingsSection>
            <ConsoleAddress key={selected.slot} slot={selected.slot} manager />
            {selected.fingerprint && (
              <SettingsSection
                title="HTTPS certificate"
                footer="Compare the SHA-256 fingerprint before entering your password on a new address."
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
                  description={t.ip || "Waiting for a network address"}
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
