import { lazy, useEffect, useState } from "react";
import { Navigate, Outlet, useLoaderData } from "react-router";

import { Button, LinkButton } from "@components/Button";
import { CopyField } from "@components/CopyField";
import { InlineError } from "@components/InlineError";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { useLocalAuthModalStore, useDeviceStore } from "@hooks/stores";
import { LocalAuthFlow } from "@routes/devices.$id.settings.access.local-auth";

import { fetchJSON } from "./ConsoleAddress";
import {
  ConsoleScope,
  type ConsoleMetadata,
  useConsoleScope,
  managerAddress,
} from "./ConsoleScope";
import { Diagnostics } from "./Diagnostics";
import { RouterKVMDisplayName } from "./DisplayName";
import { SecondFactorSettings } from "./LocalSecurity";
import { ManagerAccess } from "./ManagerAccess";
import { TargetEntities } from "./MqttEntities";
import { securityRpc, errorMessage } from "./securityRpc";
import { Updates } from "./Updates";
const Settings = lazy(() => import("@routes/devices.$id.settings"));
const Agents = lazy(() => import("@components/AgentAccessSection"));
const Broker = lazy(() => import("@routes/devices.$id.settings.mqtt"));
const VNC = lazy(() => import("@routes/devices.$id.settings.access.vnc"));
const Targets = lazy(() => import("./TargetSettings"));
const Video = lazy(() => import("@routes/devices.$id.settings.video"));

export function ManagerBoundary() {
  const meta = useLoaderData() as ConsoleMetadata;
  const setCaps = useDeviceStore(s => s.setCapabilities);
  useEffect(() => {
    setCaps(meta.capabilities ?? []);
  }, [meta, setCaps]);
  return (
    <ConsoleScope.Provider value={meta}>
      <main className="flex min-h-dvh items-center justify-center bg-surface md:p-6">
        <Settings manager />
      </main>
    </ConsoleScope.Provider>
  );
}

function OwnerSecurity() {
  const setView = useLocalAuthModalStore(s => s.setModalView);
  const [change, setChange] = useState(false),
    [idle, setIdle] = useState(""),
    [saving, setSaving] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    let mounted = true;
    void securityRpc<number>("getLocalAuthSessionTimeout")
      .then(v => {
        if (mounted) setIdle(String(v));
      })
      .catch(e => {
        if (mounted) setError(errorMessage(e));
      });
    return () => {
      mounted = false;
    };
  }, []);
  const saveTimeout = async (v: string) => {
    setSaving(true);
    setError("");
    try {
      await securityRpc("setLocalAuthSessionTimeout", { timeoutMinutes: Number(v) });
      setIdle(v);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setSaving(false);
    }
  };
  return (
    <>
      <SettingsPageHeader
        title="Security & sessions"
        description="Access to this RouterKVM installation and its consoles."
      />
      <SettingsSection title="Owner sign-in">
        <SettingsItem
          title="Owner password"
          description="One password for the installation. Each browser and KVM has its own session."
          action={
            <Button
              size="SM"
              theme="light"
              text="Change password"
              onClick={() => {
                setView("updatePassword");
                setChange(true);
              }}
            />
          }
        />
        {change && <LocalAuthFlow onClose={() => setChange(false)} />}
        <SettingsItem
          title="Sign out after inactivity"
          description="The limit is applied separately to each session."
        >
          <Select
            size="SM"
            aria-label="Session timeout"
            disabled={saving || idle === ""}
            value={idle}
            options={[
              ...new Set(["5", "15", "30", "60", "240", "1440", ...(idle ? [idle] : [])]),
            ].map(v => ({ value: v, label: v === "0" ? "No idle limit" : v + " minutes" }))}
            onChange={v => void saveTimeout(v)}
          />
        </SettingsItem>
        {error && <InlineError text={error} />}
      </SettingsSection>
      <SecondFactorSettings />
      <ManagerAccess />
    </>
  );
}
export function ManagerPage({
  section,
}: {
  section: "general" | "security" | "access" | "mqtt" | "diagnostics" | "vnc";
}) {
  const meta = useConsoleScope();
  switch (section) {
    case "general":
      return (
        <>
          <SettingsPageHeader
            title="Installation"
            description="Settings shared by every KVM on this router."
          />
          <RouterKVMDisplayName />
          <SettingsSection title="Software">
            <SettingsItem title="RouterKVM version">
              {meta?.appVersion ?? "Unavailable"}
            </SettingsItem>
            <Updates />
          </SettingsSection>
          <SettingsSection>
            <SettingsItem
              title="Owner session"
              description="Signing out here leaves your KVM console sessions alone."
              action={<SignOut />}
            />
          </SettingsSection>
        </>
      );
    case "security":
      return <OwnerSecurity />;
    case "access":
      return <Agents />;
    case "mqtt":
      return <Broker />;
    case "diagnostics":
      return (
        <>
          <Diagnostics />
          <SettingsSection title="App recovery">
            <SettingsItem
              title="Installation backup"
              description="Before a signed app migration, the installer saves a root-private backup on the router. No owner passwords or tokens are exported from this page. The installer does not silently restore an older identity or address. Use the backup and rollback notes from the installation if recovery is needed."
            />
          </SettingsSection>
        </>
      );
    case "vnc":
      return meta?.capabilities?.includes("view_only_vnc") ? (
        <VNC />
      ) : (
        <Navigate to="/manager" replace />
      );
  }
}
function SignOut() {
  const [error, setError] = useState("");
  return (
    <>
      <Button
        size="SM"
        theme="light"
        text="Sign out"
        onClick={async () => {
          try {
            const r = await fetch("/auth/logout", { method: "POST" });
            if (!r.ok) throw Error("Could not sign out");
            location.replace("/login-local");
          } catch (e) {
            setError(errorMessage(e));
          }
        }}
      />
      {error && <InlineError text={error} />}
    </>
  );
}

type EventItem = { seq: number; at: string; operation: string; status: string };
function TargetActivity() {
  const [events, setEvents] = useState<EventItem[] | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    const c = new AbortController();
    void fetchJSON<{ events: EventItem[] }>("/routerkvm/target-audit", { signal: c.signal })
      .then(v => {
        if (!c.signal.aborted) setEvents(v.events);
      })
      .catch(e => {
        if (!c.signal.aborted) setError(errorMessage(e));
      });
    return () => c.abort();
  }, []);
  return (
    <>
      <SettingsPageHeader
        title="Console activity"
        description="Recent actions recorded for this KVM only."
      />
      <SettingsSection>
        {error ? (
          <InlineError text={error} />
        ) : !events ? (
          <SettingsItem title="Loading activity" loading />
        ) : !events.length ? (
          <SettingsItem title="No activity recorded" />
        ) : (
          [...events].reverse().map(v => (
            <SettingsItem
              key={v.seq}
              title={v.operation}
              description={new Date(v.at).toLocaleString()}
            >
              {v.status}
            </SettingsItem>
          ))
        )}
      </SettingsSection>
    </>
  );
}
export function TargetPage({
  section,
}: {
  section: "general" | "mqtt" | "targets" | "diagnostics" | "macros" | "video";
}) {
  const meta = useConsoleScope(),
    owner = meta?.principal?.role === "owner";
  if (!meta?.dedicatedTarget) return <Navigate to="/" replace />;
  if (!owner && section !== "general") return <Navigate to="/settings/general" replace />;
  if (section === "mqtt") return <TargetEntities />;
  if (section === "targets") return <Targets />;
  if (section === "video") return <Video />;
  if (section === "diagnostics") return <TargetActivity />;
  if (section === "macros") return <Outlet />;
  const manager = managerAddress(meta);
  return (
    <>
      <SettingsPageHeader
        title={meta.name || "This KVM"}
        description="This console controls one computer. Its monitors share the same KVM address."
      />
      <SettingsSection title="Console">
        <SettingsItem title="KVM address">
          <CopyField value={location.origin} />
        </SettingsItem>
        {meta.deviceId && (
          <SettingsItem
            title="KVM ID"
            description="Stays the same when the name or address changes."
          >
            <CopyField value={meta.deviceId} />
          </SettingsItem>
        )}
        <SettingsItem title="Signed in as">
          {owner
            ? "Installation owner"
            : meta.principal?.role === "control"
              ? "Console control"
              : "Console viewer"}
        </SettingsItem>
        {owner && (
          <SettingsItem
            title="Name, hardware & network"
            action={<LinkButton size="SM" theme="light" to="/settings/targets" text="Manage KVM" />}
          />
        )}
      </SettingsSection>
      {owner && manager && (
        <SettingsSection title="Installation">
          <SettingsItem
            title="Manager settings"
            description="Manage the owner password, agent access, MQTT broker and software updates for the whole installation."
            action={
              <LinkButton size="SM" theme="light" to={manager + "/manager"} text="Open manager" />
            }
          />
        </SettingsSection>
      )}
    </>
  );
}
