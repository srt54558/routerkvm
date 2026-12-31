import { useEffect, useState } from "react";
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
  if (!p || p.slot !== slot) return null;
  const decide = async (accept: boolean, navigation = false, stop = false) => {
    const id = p.id;
    setP(null);
    await fetch("/routerkvm/hid/review?slot=" + encodeURIComponent(slot), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id, accept, navigation, stop }),
    }).catch(() => {});
  };
  if (p.until)
    return (
      <div role="status" className="absolute top-2 left-2 z-50 rounded bg-black/90 p-2 text-white">
        Agent navigation active: {p.tokenId} on {slot} · {p.remaining} left{" "}
        <button onClick={() => void decide(false, false, true)}>Stop now</button>
      </div>
    );
  return (
    <div
      role="alert"
      className="absolute top-2 left-2 z-50 max-w-sm rounded bg-black/90 p-2 text-white"
    >
      <strong>Agent requests one input</strong>
      <p>
        {p.summary} on {slot}
      </p>
      <small>Token {p.tokenId}</small>
      <div>
        <button onClick={() => void decide(false)}>Reject</button>
        {" · "}
        <button onClick={() => void decide(true)}>Allow this action once</button>
        {p.navigation && (
          <button onClick={() => void decide(true, true)}>
            Allow pointer moves and navigation keys for 15s (8 actions total)
          </button>
        )}
      </div>
    </div>
  );
}
