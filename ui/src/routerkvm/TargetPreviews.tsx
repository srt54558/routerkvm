import { useEffect, useState } from "react";

import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";

import { available, viewUrl, type Registry } from "./target-model";
export function Fleet({ registry }: { registry: Registry }) {
  const [enabled, setEnabled] = useState(false),
    [images, setImages] = useState<Record<string, string>>({});
  useEffect(() => {
    if (!enabled) return;
    let disposed = false,
      previous: string[] = [],
      timer = 0;
    const controller = new AbortController();
    async function fetchPreviews() {
      if (!document.hidden) {
        const monitors = available(registry)
          .flatMap(p => p.monitors.map(m => ({ slot: p.id, monitor: m.id })))
          .slice(0, 4);
        const fresh: string[] = [];
        const values = await Promise.all(
          monitors.map(async entry => {
            const id = entry.slot + "/" + entry.monitor;
            try {
              const r = await fetch("/flint/screenshot.jpg?" + new URLSearchParams(entry), {
                signal: controller.signal,
                cache: "no-store",
              });
              if (!r.ok || disposed) return [id, ""];
              const u = URL.createObjectURL(await r.blob());
              fresh.push(u);
              return [id, u];
            } catch {
              return [id, ""];
            }
          }),
        );
        if (disposed) {
          fresh.forEach(url => URL.revokeObjectURL(url));
          return;
        }
        setImages(Object.fromEntries(values));
        previous.forEach(url => URL.revokeObjectURL(url));
        previous = fresh;
      }
      if (!disposed) timer = window.setTimeout(fetchPreviews, 1000);
    }
    void fetchPreviews();
    return () => {
      disposed = true;
      controller.abort();
      clearTimeout(timer);
      previous.forEach(url => URL.revokeObjectURL(url));
      setImages({});
    };
  }, [enabled, registry]);
  return (
    <SettingsSection
      title="Monitor previews"
      footer="Up to four monitors. Selecting a preview opens that monitor's console."
    >
      <SettingsItem
        title="Live previews"
        description="Refresh once per second while this page is visible."
      >
        <Switch checked={enabled} onChange={e => setEnabled(e.target.checked)} />
      </SettingsItem>
      {enabled && (
        <div className="grid gap-3 sm:grid-cols-2">
          {available(registry)
            .flatMap(p => p.monitors.map(m => ({ p, m })))
            .slice(0, 4)
            .map(({ p, m }) => {
              const u = images[p.id + "/" + m.id];
              return (
                <a
                  key={p.id + "/" + m.id}
                  href={viewUrl(p.id, m.id)}
                  className="overflow-hidden rounded-lg bg-control text-ink ring-1 ring-line focus-visible:ring-accent"
                >
                  {u ? (
                    <img alt="" className="aspect-video w-full object-contain" src={u} />
                  ) : (
                    <span className="grid aspect-video place-items-center text-xs text-ink-subtle">
                      No fresh frame
                    </span>
                  )}
                  <span className="block p-2 text-sm font-medium">
                    {p.name} · {m.name}
                  </span>
                </a>
              );
            })}
          {!available(registry).some(p => p.monitors.length > 0) && (
            <p className="text-sm text-ink-subtle">Pair a monitor to see a preview.</p>
          )}
        </div>
      )}
    </SettingsSection>
  );
}
