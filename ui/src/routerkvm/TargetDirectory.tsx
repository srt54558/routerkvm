import { ArrowSquareOutIcon } from "@phosphor-icons/react/ArrowSquareOut";
import { useEffect, useState } from "react";

import { RouterBrand } from "@/routerkvm/Brand";

type Target = { slot: string; name: string; mac: string; ip: string; fingerprint: string };
export default function TargetDirectory() {
  const [targets, setTargets] = useState<Target[] | null>(null);
  const [error, setError] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    void fetch("/routerkvm/targets", { cache: "no-store", signal: controller.signal })
      .then(async response => {
        if (response.status === 401) {
          window.location.assign("/login-local?reason=session_expired");
          return;
        }
        if (!response.ok) throw new Error("Directory unavailable");
        setTargets((await response.json()) as Target[]);
      })
      .catch(() => {
        if (!controller.signal.aborted) setError(true);
      });
    return () => controller.abort();
  }, []);
  return (
    <main className="h-dvh overflow-y-auto bg-canvas text-ink">
      <header className="border-b border-line bg-column">
        <div className="mx-auto max-w-3xl px-5 py-4">
          <RouterBrand />
        </div>
      </header>
      <div className="mx-auto max-w-3xl px-5 py-6">
        <h1 className="text-xl font-semibold">Consoles</h1>
        {error && (
          <p role="alert" className="mt-4 text-danger-ink">
            Could not load consoles.
          </p>
        )}
        {!error && !targets && <p className="mt-4 text-ink-muted">Loading…</p>}
        {targets?.length === 0 && <p className="mt-4 text-ink-muted">No consoles available.</p>}
        <div className="mt-3 divide-y divide-line border-t border-line">
          {targets?.map(target => (
            <section key={target.slot} className="py-4">
              <div className="flex items-center justify-between gap-4">
                <div className="min-w-0">
                  <h2 className="truncate font-semibold">{target.name}</h2>
                  <p className="mt-1 font-mono text-sm text-ink-muted">{target.ip}</p>
                </div>
                <a
                  className="inline-flex shrink-0 items-center gap-1 text-sm font-medium text-accent-ink hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
                  href={`https://${target.ip}/`}
                >
                  Open <ArrowSquareOutIcon size={16} />
                </a>
              </div>
              <details className="mt-3 text-sm">
                <summary className="cursor-pointer text-ink-muted">Details</summary>
                <dl className="mt-3 space-y-2">
                  <div>
                    <dt className="text-ink-muted">MAC address</dt>
                    <dd className="font-mono">{target.mac}</dd>
                  </div>
                  <div>
                    <dt className="text-ink-muted">Certificate SHA-256</dt>
                    <dd className="font-mono text-xs break-all">{target.fingerprint}</dd>
                  </div>
                </dl>
                <a
                  className="mt-3 inline-block text-accent-ink underline underline-offset-4"
                  href={`/routerkvm/target-cert/${encodeURIComponent(target.slot)}.crt`}
                  download
                >
                  Download certificate
                </a>
              </details>
            </section>
          ))}
        </div>
      </div>
    </main>
  );
}
