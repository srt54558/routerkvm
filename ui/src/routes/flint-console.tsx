import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { Button } from "@components/Button";
import { NavbarBrand } from "@components/NavbarBrand";
import { ScreenHeading, VideoScreen } from "@components/VideoScreen";
import Container from "@components/Container";

type Status = { state: string; viewers: number; frames: number; age_ms: number };

// Flint's source already outputs complete JPEGs. Use the browser's native multipart
// image decoder; never create a canvas, MediaRecorder, WASM codec or frame poll loop.
export default function FlintConsole() {
  const [paused, setPaused] = useState(false);
  const [hidden, setHidden] = useState(document.hidden);
  const [expanded, setExpanded] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [viewId,setViewId] = useState("");
  const [status, setStatus] = useState<Status | null>(null);
  const [dim, setDim] = useState("");
  const [localFrame, setLocalFrame] = useState(false);
  const ref = useRef<HTMLImageElement>(null);
  const nav = useNavigate();
  useEffect(() => {
    const changed = () => setHidden(document.hidden);
    const hide = () => setHidden(true);
    document.addEventListener("visibilitychange", changed);
    window.addEventListener("pagehide", hide);
    window.addEventListener("pageshow", changed);
    return () => { document.removeEventListener("visibilitychange", changed); window.removeEventListener("pagehide", hide); window.removeEventListener("pageshow", changed); };
  }, []);
  const live = !paused && !hidden;
  useEffect(() => {
    setViewId("");
    if (!live) return;
    let closed = false, lease = "";
    let retry: ReturnType<typeof setTimeout> | undefined;
    const stop = (id: string) => {if(id) void fetch("/flint/stop",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({id}),keepalive:true}).catch(()=>{});};
    void fetch("/flint/open",{method:"POST"}).then(async r=>{
      if(!r.ok) throw Error();
      const {id} = await r.json() as {id:string};
      if(closed){stop(id);return;} lease=id;setViewId(id);
    }).catch(()=>{if(!closed)retry=setTimeout(()=>setAttempt(a=>a+1),1800);});
    return ()=>{closed=true;if(retry)clearTimeout(retry);stop(lease);};
  }, [live,attempt]);
  useEffect(() => {
    setLocalFrame(false); setDim("");
    if (!live) return;
    let off = false;
    const c = new AbortController();
    const update = async () => {
      try {
        const res = await fetch("/flint/status", {cache:"no-store", signal:c.signal});
        if (off) return;
        if (res.status === 401) { void nav("/login-local?reason=session_expired"); return; }
        if (!res.ok) throw Error();
        const value = await res.json() as Status;
        if (!off) { setStatus(value); const img=ref.current; setLocalFrame(Boolean(img?.naturalWidth && img?.naturalHeight)); if(img?.naturalWidth) setDim(img.naturalWidth+" × "+img.naturalHeight); }
      } catch { if(!off) setStatus(null); }
    };
    void update();
    const timer = setInterval(() => void update(), 2000);
    return () => {off = true; c.abort(); clearInterval(timer);};
  }, [live, nav, attempt]);
  const errorTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => { if(errorTimer.current) clearTimeout(errorTimer.current); },[live,attempt]);
  useEffect(() => {const esc=(e: KeyboardEvent)=>{if(e.key==="Escape")setExpanded(false);};window.addEventListener("keydown",esc);return ()=>window.removeEventListener("keydown",esc);},[]);
  const active = live && localFrame && status?.state === "streaming";
  return <main className="flex h-dvh flex-col bg-column text-ink">
    {!expanded && <header className="border-b border-line"><Container><div className="flex min-h-14 flex-wrap items-center justify-between gap-2 py-2">
      <div className="flex items-center gap-3"><NavbarBrand/><span className="text-sm font-semibold">M6 Ultra HDMI</span></div>
      <div className="flex gap-2">
        <Button size="SM" theme="light" onClick={()=>setPaused(!paused)} text={paused?"Resume video":"Pause video"}/>
        <Button size="SM" theme="light" onClick={()=>setExpanded(true)} text="Expand"/>
        <Button size="SM" theme="blank" onClick={async()=>{if((await fetch("/auth/logout",{method:"POST"})).ok){setPaused(true);void nav("/login-local");}}} text="Log out"/>
      </div>
    </div></Container></header>}
    <section aria-label="HDMI display" className="relative min-h-0 flex-1 overflow-hidden bg-black">
      {live && viewId && <img key={viewId} ref={ref} src={"/flint/video.mjpeg?id="+viewId} alt="Live M6 Ultra HDMI" data-testid="flint-hdmi" className="h-full w-full object-contain" onLoad={(e)=>setLocalFrame(e.currentTarget.naturalWidth>0)} onError={()=>{setLocalFrame(false);if(errorTimer.current)clearTimeout(errorTimer.current);errorTimer.current=setTimeout(()=>setAttempt(a=>a+1),1800);}}/>}
      {(!live || !active) && <div className="absolute inset-0"><VideoScreen><ScreenHeading large busy={live} title={paused?"Video paused":status?.state==="device-busy"?"Capture device is busy":"Waiting for HDMI"} description={paused?"Resume to open the capture card.":status?.state==="device-busy"?"Close the other viewer. JetKVM will retry.":"The USB capture opens only while a viewer is connected."}/></VideoScreen></div>}
      {expanded && <div className="absolute right-2 top-2"><Button size="SM" theme="light" text="Exit expanded view" onClick={()=>setExpanded(false)}/></div>}
    </section>
    {!expanded && <footer className="flex flex-wrap justify-between gap-x-4 gap-y-1 border-t border-line px-5 py-2 text-xs text-ink-muted" aria-live="polite">
      <span>{active?"Live":paused?"Paused":status?.state??"Connecting"} · {dim || "HDMI"} · Native MJPEG</span><span>Flint 4 · View only · USB input and media unavailable</span>
    </footer>}
  </main>;
}
