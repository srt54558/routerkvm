import { ArrowSquareOutIcon } from "@phosphor-icons/react/ArrowSquareOut";
import { useEffect, useState } from "react";

import { RouterBrand } from "@/routerkvm/Brand";
import { LinkButton } from "@components/Button";
import Card, { Panel } from "@components/Card";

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
        <div className="mx-auto flex max-w-6xl items-center justify-between px-5 py-5 sm:px-8">
          <RouterBrand />
          <span className="text-sm text-ink-muted">Management directory</span>
        </div>
      </header>
      <div className="mx-auto max-w-6xl px-5 py-10 sm:px-8 sm:py-14">
        <div className="mb-9 max-w-2xl">
          <p className="mb-3 text-xs font-semibold tracking-widest text-accent uppercase">
            Your local network
          </p>
          <h1 className="text-3xl font-semibold tracking-tight sm:text-4xl">Choose a console</h1>
          <p className="mt-3 leading-relaxed text-ink-muted">
            Each console has its own address and certificate. Verify its SHA-256 fingerprint before
            trusting the connection.
          </p>
        </div>
        {error && (
          <p role="alert" className="text-danger-ink">
            The directory could not be loaded. Refresh the page to try again.
          </p>
        )}
        {!error && !targets && <p className="text-ink-muted">Loading consoles…</p>}
        {targets && targets.length === 0 && (
          <p className="text-ink-muted">No consoles are available.</p>
        )}
        <div className="grid gap-5 md:grid-cols-2">
          {targets?.map(target => (
            <Panel key={target.slot} className="p-5 sm:p-6">
              <div className="flex items-start justify-between gap-4">
                <div>
                  <p className="mb-1 text-xs font-semibold tracking-wider text-ink-subtle uppercase">
                    Console
                  </p>
                  <h2 className="text-xl font-semibold">{target.name}</h2>
                </div>
              </div>
              <div className="mt-6">
                <LinkButton
                  to={`https://${target.ip}/`}
                  target="_self"
                  text="Open console"
                  size="MD"
                  theme="primary"
                  TrailingIcon={ArrowSquareOutIcon}
                />
              </div>
              <Card className="mt-6 p-4">
                <dl className="grid gap-3 text-sm">
                  <div className="flex flex-wrap justify-between gap-x-4">
                    <dt className="text-ink-muted">IPv4 address</dt>
                    <dd className="font-mono">{target.ip}</dd>
                  </div>
                  <div className="flex flex-wrap justify-between gap-x-4">
                    <dt className="text-ink-muted">MAC address</dt>
                    <dd className="font-mono">{target.mac}</dd>
                  </div>
                </dl>
              </Card>
              <details className="mt-5">
                <summary className="cursor-pointer text-sm font-medium text-ink-muted">
                  Certificate details
                </summary>
                <p className="mt-4 text-xs font-semibold text-ink-muted">SHA-256 fingerprint</p>
                <p className="mt-2 font-mono text-xs leading-relaxed break-all">
                  {target.fingerprint}
                </p>
                <a
                  className="mt-3 inline-block text-sm font-medium text-accent-ink underline underline-offset-4"
                  href={`/routerkvm/target-cert/${encodeURIComponent(target.slot)}.crt`}
                  download
                >
                  Download certificate
                </a>
              </details>
            </Panel>
          ))}
        </div>
      </div>
    </main>
  );
}
