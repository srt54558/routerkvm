import { useCallback, useEffect, useState } from "react";

import { useRouterKVMTransport } from "@/routerkvm/transport";

export type TargetPresence = {
  configured: boolean;
  state: string;
};

export type PresenceSnapshot =
  | { status: "idle" }
  | { status: "loading" }
  | { status: "ready"; configured: boolean; state: string }
  | { status: "error"; message: string };

export function parseTargetPresence(value: unknown): TargetPresence | null {
  if (!value || typeof value !== "object") return null;
  const record = value as Record<string, unknown>;
  if (typeof record.configured !== "boolean" || typeof record.state !== "string") return null;
  const state = record.state.trim().toLowerCase();
  return { configured: record.configured, state: state || "unknown" };
}

// Presence is scoped to one slot and reset whenever the target, transport or
// browser connectivity changes, so a previous computer's status is never shown.
export function useTargetPresence(enabled: boolean, slot: string) {
  const connection = useRouterKVMTransport(state => state.status);
  const [scopedSnapshot, setScopedSnapshot] = useState<{ slot: string; value: PresenceSnapshot }>({
    slot,
    value: { status: "idle" },
  });
  const snapshot = scopedSnapshot.slot === slot ? scopedSnapshot.value : { status: "loading" as const };
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => setRevision(value => value + 1), []);

  useEffect(() => {
    const setSnapshot = (value: PresenceSnapshot) => setScopedSnapshot({ slot, value });
    if (!enabled) {
      setSnapshot({ status: "idle" });
      return;
    }
    if (!slot) {
      setSnapshot({ status: "error", message: "No target selected." });
      return;
    }

    let active = true;
    let sequence = 0;
    let inFlight: AbortController | null = null;
    setSnapshot({ status: "loading" });

    const check = async () => {
      if (!active) return;
      if (typeof navigator !== "undefined" && navigator.onLine === false) {
        sequence++;
        inFlight?.abort();
        inFlight = null;
        setSnapshot({
          status: "error",
          message: "Connection lost. Presence will update when you reconnect.",
        });
        return;
      }

      const id = ++sequence;
      inFlight?.abort();
      const controller = new AbortController();
      inFlight = controller;
      try {
        const response = await fetch(
          "/routerkvm/integrations/presence?target=" + encodeURIComponent(slot),
          { signal: controller.signal, cache: "no-store" },
        );
        if (!response.ok) {
          throw new Error(
            response.status === 401
              ? "Session expired. Sign in again to check presence."
              : "Presence check failed.",
          );
        }
        const presence = parseTargetPresence(await response.json());
        if (!presence) throw new Error("Presence response was invalid.");
        if (active && sequence === id) setSnapshot({ status: "ready", ...presence });
      } catch (error) {
        if (!active || controller.signal.aborted || sequence !== id) return;
        const message =
          error instanceof Error && /^(Presence|Session)/.test(error.message)
            ? error.message
            : "Presence is unavailable. Check the connection and try again.";
        setSnapshot({ status: "error", message });
      }
    };

    const offline = () => {
      if (!active) return;
      sequence++;
      inFlight?.abort();
      inFlight = null;
      setSnapshot({
        status: "error",
        message: "Connection lost. Presence will update when you reconnect.",
      });
    };
    const online = () => {
      if (!active) return;
      setSnapshot({ status: "loading" });
      void check();
    };

    if (typeof window !== "undefined") {
      window.addEventListener("offline", offline);
      window.addEventListener("online", online);
    }
    void check();
    const timer = setInterval(() => void check(), 10_000);

    return () => {
      active = false;
      sequence++;
      inFlight?.abort();
      clearInterval(timer);
      if (typeof window !== "undefined") {
        window.removeEventListener("offline", offline);
        window.removeEventListener("online", online);
      }
    };
  }, [connection, enabled, revision, slot]);

  return { presence: snapshot, refresh };
}
