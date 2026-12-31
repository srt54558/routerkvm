import { useEffect, useState } from "react";

import { available, endpoint, read, type Registry, type Target } from "./target-model";
const changed = "routerkvm:targets-saved";
export function announceTargetSave(registry: Registry) {
  window.dispatchEvent(new CustomEvent<Registry>(changed, { detail: registry }));
}
export function useTargetChoices() {
  const [targets, setTargets] = useState<Target[]>([]);
  useEffect(() => {
    const c = new AbortController();
    let changedSinceRequest = false;
    const update = (event: Event) => {
      changedSinceRequest = true;
      setTargets(available((event as CustomEvent<Registry>).detail));
    };
    window.addEventListener(changed, update);
    void read<Registry>(endpoint, c.signal)
      .then(r => {
        if (!c.signal.aborted && !changedSinceRequest) setTargets(available(r));
      })
      .catch(() => {});
    return () => {
      c.abort();
      window.removeEventListener(changed, update);
    };
  }, []);
  return targets;
}
