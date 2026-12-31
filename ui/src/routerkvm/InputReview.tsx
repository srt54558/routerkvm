import { useEffect, useRef, useState } from "react";
import toast from "react-hot-toast";

import AgentOverlay from "@components/AgentOverlay";
import { CheckboxWithLabel } from "@components/Checkbox";
import { ConfirmDialog, DialogList } from "@components/ConfirmDialog";
type Pending = {
  id: string;
  slot: string;
  tokenId: string;
  summary?: string;
  navigation?: boolean;
  remaining?: number;
  until?: string;
};
export default function InputReview({ slot }: { slot: string }) {
  const [p, setP] = useState<Pending | null>(null);
  useEffect(() => {
    const c = new AbortController();
    let busy = false;
    const tick = async () => {
      if (busy || document.hidden) return;
      busy = true;
      try {
        const r = await fetch("/routerkvm/hid/review?slot=" + encodeURIComponent(slot), {
          cache: "no-store",
          signal: c.signal,
        });
        if (!c.signal.aborted) setP(r.ok ? await r.json() : null);
      } catch {
        if (!c.signal.aborted) setP(null);
      } finally {
        busy = false;
      }
    };
    void tick();
    const t = setInterval(() => void tick(), 1500);
    return () => {
      c.abort();
      clearInterval(t);
    };
  }, [slot]);
  const [navigationRequest, setNavigationRequest] = useState<string | null>(null);
  const sending = useRef(false);
  if (!p || p.slot !== slot) return null;
  const decide = async (accept: boolean, navigation = false, stop = false) => {
    if (sending.current) return;
    sending.current = true;
    try {
      const r = await fetch("/routerkvm/hid/review?slot=" + encodeURIComponent(slot), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id: p.id, accept, navigation, stop }),
      });
      if (!r.ok) throw Error();
      setP(null);
    } catch {
      toast.error("Couldn't confirm the input decision. Check the connection.");
    } finally {
      sending.current = false;
      setNavigationRequest(null);
    }
  };
  if (p.until)
    return (
      <AgentOverlay
        state="agent"
        kind="api"
        tokenName={p.tokenId}
        lastAction={`Navigation · ${slot} · ${p.remaining ?? 0} actions left`}
        actionLabel="Stop now"
        onTakeControl={() => void decide(false, false, true)}
        onResume={() => {}}
      />
    );
  const allowNavigation = p.navigation === true && navigationRequest === p.id;
  return (
    <ConfirmDialog
      key={p.id}
      open
      variant="warning"
      title="Allow device input?"
      description={`Token ${p.tokenId} is requesting control of ${slot}.`}
      cancelText="Reject"
      confirmText={allowNavigation ? "Allow navigation" : "Allow once"}
      onClose={() => void decide(false)}
      onConfirm={() => void decide(true, allowNavigation)}
    >
      <DialogList title="Requested action" items={[p.summary || "Input request"]} />
      {p.navigation && (
        <CheckboxWithLabel
          size="SM"
          label="Allow brief navigation"
          description="Up to 8 pointer moves or navigation keys over 15 seconds. Stop at any time."
          checked={allowNavigation}
          onChange={e => setNavigationRequest(e.target.checked ? p.id : null)}
        />
      )}
    </ConfirmDialog>
  );
}
