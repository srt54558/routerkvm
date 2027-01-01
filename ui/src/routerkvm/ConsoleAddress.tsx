import { useCallback, useEffect, useRef, useState } from "react";

import { Button, LinkButton } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { CopyField } from "@components/CopyField";
import { InlineError } from "@components/InlineError";
import InputField from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

type Mode = "dhcp" | "static";
type Network = {
  slot: string;
  name: string;
  hostname: string;
  mac: string;
  mode: Mode;
  staticIP: string;
  currentIP: string;
  managementIP: string;
  managementPort: number;
  subnet: string;
  pending?: boolean;
  deadline?: number;
  ready?: boolean;
};

export function ipv4(s: string): number | undefined {
  if (typeof s !== "string") return undefined;
  const parts = s.split(".");
  if (parts.length !== 4 || !parts.every(p => /^(0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255))
    return undefined;
  return parts.reduce((n, p) => n * 256 + Number(p), 0);
}

function validate(ip: string, subnet: string, management: string) {
  const n = ipv4(ip),
    [base, prefix] = subnet.split("/"),
    b = ipv4(base);
  if (n === undefined) return "Enter an IPv4 address, for example 192.168.8.25.";
  if (ip === management) return "This address belongs to the router.";
  if (b === undefined || !/^\d+$/.test(prefix) || +prefix > 32)
    return "The management network could not be verified.";
  const span = 2 ** (32 - Number(prefix)),
    first = Math.floor(b / span) * span;
  if (n <= first || n >= first + span - 1) return "Use a free host address inside " + subnet + ".";
  return "";
}

export async function fetchJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const reply = await fetch(path, { ...init, cache: "no-store" });
  if (reply.status === 401) throw new Error("Your session expired. Sign in again.");
  if (!reply.ok) {
    const body = await reply.text();
    let message: string;
    try {
      message = JSON.parse(body)?.error || "";
    } catch {
      message = body;
    }
    throw new Error(message.trim().slice(0, 250) || "The request could not be completed.");
  }
  return reply.json();
}

export default function ConsoleAddress({
  slot,
  manager = false,
}: {
  slot: string;
  manager?: boolean;
}) {
  const [net, setNet] = useState<Network | null>(null);
  const [mode, setMode] = useState<Mode>("dhcp"),
    [ip, setIP] = useState("");
  const [error, setError] = useState(""),
    [note, setNote] = useState("");
  const [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false);
  const [watch, setWatch] = useState(false);
  const endpoint = "/routerkvm/network?" + new URLSearchParams({ slot });
  const pendingRef = useRef(false);
  const sync = useCallback(
    (v: Network) => {
      if (v.slot !== slot) throw new Error("The returned address belongs to another console.");
      setNet(v);
      setMode(v.mode);
      setIP(v.staticIP || "");
      setWatch(!!v.pending);
      if (pendingRef.current && !v.pending)
        setNote("Address change finished. The current settings are shown below.");
      pendingRef.current = !!v.pending;
    },
    [slot],
  );
  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const v = await fetchJSON<Network>(endpoint, { signal });
        if (!signal?.aborted) {
          sync(v);
          setError("");
        }
      } catch (e) {
        if (!signal?.aborted)
          setError(e instanceof Error ? e.message : "Could not read the address.");
      }
    },
    [endpoint, sync],
  );
  useEffect(() => {
    const c = new AbortController();
    void load(c.signal);
    return () => c.abort();
  }, [load]);
  useEffect(() => {
    if (!watch) return;
    const c = new AbortController();
    const timer = window.setInterval(() => {
      if (!document.hidden) void load(c.signal);
    }, 2000);
    return () => {
      c.abort();
      clearInterval(timer);
    };
  }, [watch, load]);

  async function apply(action?: "confirm" | "revert") {
    if (!net || busy) return;
    setConfirm(false);
    setBusy(true);
    setError("");
    setNote("");
    try {
      const expected = { expectedMode: net.mode, expectedStaticIP: net.staticIP || "" };
      sync(
        await fetchJSON<Network>(endpoint, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(
            action
              ? { ...expected, action }
              : { ...expected, mode, staticIP: mode === "static" ? ip.trim() : "" },
          ),
        }),
      );
      setNote(
        action === "confirm"
          ? "New address kept."
          : action === "revert"
            ? "Previous address requested."
            : "Address change requested. Keep the new address only after it becomes reachable.",
      );
    } catch (e) {
      setError(e instanceof Error ? e.message : "Could not verify the result.");
      if (!action && e instanceof TypeError) setWatch(true);
    } finally {
      setBusy(false);
    }
  }
  if (!net)
    return error ? (
      <InlineError text={error} onRetry={() => void load()} />
    ) : (
      <p role="status" className="text-sm text-ink-subtle">
        Reading network settings…
      </p>
    );
  const invalid = mode === "static" ? validate(ip.trim(), net.subnet, net.managementIP) : "";
  const changed = mode !== net.mode || (mode === "static" && ip.trim() !== net.staticIP);
  const recovery =
    ipv4(net.managementIP) !== undefined &&
    Number.isInteger(net.managementPort) &&
    net.managementPort > 0 &&
    net.managementPort <= 65535
      ? "https://" + net.managementIP + ":" + net.managementPort + "/"
      : "";
  return (
    <>
      <SettingsSection
        title="LAN address"
        description="This address opens only this KVM. Its monitors share the same address."
      >
        <SettingsItem
          title={net.pending && !net.ready ? "Last reported IP" : "Current IP"}
          status={net.currentIP && (!net.pending || net.ready) ? "ok" : "attention"}
          description={net.currentIP || "Waiting for a network address."}
        />
        <SettingsItem title="Address assignment">
          <Select
            size="SM"
            aria-label="Address assignment"
            disabled={busy || !!net.pending}
            value={mode}
            options={[
              { value: "dhcp", label: "Automatic (DHCP)" },
              { value: "static", label: "Static IPv4" },
            ]}
            onChange={v => {
              setMode(v as Mode);
              setNote("");
            }}
          />
        </SettingsItem>
        {mode === "static" && (
          <SettingsItem
            title="Static IPv4"
            description={"Use an unused address outside the DHCP pool in " + net.subnet + "."}
          >
            <InputField
              size="SM"
              aria-label="Static IPv4"
              value={ip}
              disabled={busy || !!net.pending}
              onChange={e => setIP(e.target.value)}
            />
          </SettingsItem>
        )}
      </SettingsSection>
      <SettingsSection
        title="Router identity"
        footer={
          mode === "dhcp"
            ? "To choose a fixed address from GL.iNet, reserve this MAC in the router’s DHCP settings and keep this console on Automatic."
            : "Static IPs are managed here. The KVM sends its hostname and uses router DHCP reservations only in Automatic mode."
        }
      >
        <SettingsItem title="DHCP hostname" description={net.hostname} />
        <SettingsItem
          title="Permanent MAC"
          description="Stays the same when you rename the KVM or change its address."
          action={<CopyField value={net.mac} />}
        />
      </SettingsSection>
      {net.pending ? (
        <SettingsSection
          title="Confirm the new address"
          footer="Unconfirmed changes revert automatically. Keep the manager open while reconnecting."
        >
          <SettingsItem
            title={net.ready ? "Address reported ready" : "Waiting for the new address"}
            status={net.ready ? "ok" : "attention"}
            description={
              net.deadline
                ? "Confirm before " + new Date(net.deadline * 1000).toLocaleTimeString() + "."
                : "The previous configuration is available for rollback."
            }
          />
          <div className="flex flex-wrap gap-2">
            <Button
              size="SM"
              theme="primary"
              text="Keep new address"
              disabled={!net.ready || busy}
              onClick={() => void apply("confirm")}
            />
            <Button
              size="SM"
              theme="light"
              text="Revert change"
              disabled={busy}
              onClick={() => void apply("revert")}
            />
          </div>
        </SettingsSection>
      ) : (
        <div className="flex flex-wrap gap-2">
          <Button
            size="SM"
            theme="primary"
            text="Apply address"
            disabled={!changed || busy || !!invalid}
            onClick={() => setConfirm(true)}
          />
        </div>
      )}
      {invalid && changed && <InlineError text={invalid} />}
      {error && <InlineError text={error} onRetry={() => void load()} />}
      {note && (
        <p role="status" className="text-sm text-ink-subtle">
          {note}
        </p>
      )}
      {!manager && recovery && (
        <LinkButton
          size="SM"
          theme="light"
          to={recovery}
          target="_blank"
          text="Open management directory"
        />
      )}
      <ConfirmDialog
        open={confirm}
        onClose={() => setConfirm(false)}
        title="Change this KVM’s address?"
        description="This console may disconnect. Open the management directory to find its new address and certificate. You may need to sign in again."
        confirmText="Change address"
        onConfirm={() => void apply()}
      >
        {!manager && recovery && (
          <LinkButton
            size="SM"
            theme="light"
            to={recovery}
            target="_blank"
            text="Open manager before changing address"
          />
        )}
      </ConfirmDialog>
    </>
  );
}
