import { useEffect, useState } from "react";
type Profile = {
  id: string;
  name: string;
  monitors: { id: string; name: string }[];
  replaces?: string;
};
export function useTargetChoices() {
  const [targets, setTargets] = useState<Profile[]>([]);
  useEffect(() => {
    const c = new AbortController();
    void fetch("/routerkvm/targets", { cache: "no-store", signal: c.signal })
      .then(async r => {
        if (!r.ok) return;
        const data = (await r.json()) as { profiles: Profile[] };
        if (!c.signal.aborted)
          setTargets(data.profiles.filter(p => !data.profiles.some(t => t.replaces === p.id)));
      })
      .catch(() => {});
    return () => c.abort();
  }, []);
  return targets;
}
