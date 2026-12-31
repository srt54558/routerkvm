import mark from "./routerkvm.svg";

export function RouterBrand({ compact = false }: { compact?: boolean }) {
  return (
    <span className="inline-flex items-center gap-1.5 text-[16px] font-semibold tracking-tight text-ink">
      <img src={mark} className="size-6" alt={compact ? "RouterKVM" : ""} />
      {!compact && "RouterKVM"}
    </span>
  );
}

export function RouterIllustration({compact=false}:{compact?:boolean}) {
  return (
    <div className={`relative grid h-full place-items-center overflow-hidden rounded-md bg-surface ${compact?"min-h-[220px]":"min-h-[560px]"}`}>
      <div className="absolute inset-0 opacity-30" style={{ backgroundImage: "radial-gradient(var(--color-ink-subtle) 0.8px, transparent 1px)", backgroundSize: "16px 16px", maskImage: "radial-gradient(ellipse at center, black, transparent 70%)" }} />
      <svg viewBox="0 0 400 320" className="relative w-4/5 max-w-[500px] text-accent" fill="none" aria-hidden>
        <rect x="83" y="46" width="234" height="146" rx="14" className="fill-canvas stroke-line-strong" strokeWidth="2"/>
        <rect x="92" y="55" width="216" height="128" rx="7" className="fill-surface stroke-line"/>
        <path d="M200 192v30m-34 0h68" className="stroke-line-strong" strokeWidth="6" strokeLinecap="round"/>
        <path d="M123 193v21q0 12 12 12h3q12 0 12 12v12" stroke="currentColor" strokeDasharray="4 5" strokeWidth="2"/>
        <rect x="112" y="247" width="176" height="32" rx="9" className="fill-canvas stroke-line-strong" strokeWidth="2"/>
        <path d="M127 263h10m6 0h10m6 0h10" stroke="currentColor" strokeWidth="4" strokeLinecap="round"/>
        <circle cx="269" cy="263" r="3" fill="#10b981"/>
        <image href={mark} x="171" y="90" width="58" height="58"/>
      </svg>
    </div>
  );
}
