import {useEffect} from "react";
import {create} from "zustand";
import {useRouterKVMOcrImage} from "./ocr-frame";
import {useRouterKVMTransport} from "./transport";

// Deliberately browser-session-only: targets, patterns and screen text are not persisted.
export const useCrashWatch=create<{
 enabled:boolean; pattern:string; note:string;
}>(()=>({enabled:false,pattern:"kernel panic\nstop code\nyour device ran into a problem",note:"Off"}));
export function useCrashWatchLoop(live:boolean){
 const enabled=useCrashWatch(s=>s.enabled), pattern=useCrashWatch(s=>s.pattern);
 useEffect(()=>{
  if(!enabled||!live)return;
  const abort=new AbortController();let busy=false;
  let hadFrames=false,previous=-1,lastFrameAt=performance.now();
  const notified:Record<string,number>={};const params=new URLSearchParams(location.search);
  const target=params.get("slot")??"default",monitor=params.get("monitor")??"primary";
  const send=async(event:"ocr_match"|"stream_stalled")=>{
   const now=performance.now();if(notified[event]!==undefined&&now-notified[event]<60000)return;notified[event]=now;
   const q=new URLSearchParams({target,monitor});
   const r=await fetch("/routerkvm/integrations/alert?"+q,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({event}),signal:abort.signal});
   if(!abort.signal.aborted)useCrashWatch.setState({note:r.ok?"Redacted alert sent":"Alert not accepted: check MQTT alert settings"});
  };
  const sample=async()=>{
   if(busy||document.hidden||abort.signal.aborted)return;busy=true;
   const c=document.createElement("canvas");
   try{
    const transport=useRouterKVMTransport.getState();if(transport.frames!==previous){if(transport.localFrame)hadFrames=true;previous=transport.frames;lastFrameAt=performance.now()}
    if(hadFrames&&performance.now()-lastFrameAt>=30000){await send("stream_stalled");return}
    const src=useRouterKVMOcrImage.getState().image;if(!src||!transport.localFrame||transport.status!=="streaming")return;
    const w=src instanceof HTMLCanvasElement?src.width:src.naturalWidth,h=src instanceof HTMLCanvasElement?src.height:src.naturalHeight;if(!w||!h)return;
    const scale=Math.min(1,1280/w,720/h);c.width=Math.round(w*scale);c.height=Math.round(h*scale);
    const ctx=c.getContext("2d");if(!ctx)return;ctx.drawImage(src,0,0,c.width,c.height);
    const {performOcr}=await import("@components/OcrOverlay");if(abort.signal.aborted)return;
    const text=(await performOcr(c)).toLowerCase();if(abort.signal.aborted)return;
    const phrases=pattern.split("\n").map(x=>x.trim().toLowerCase()).filter(x=>x.length>=3&&x.length<=100).slice(0,8);
    if(phrases.some(p=>text.includes(p)))await send("ocr_match")
   }catch{if(!abort.signal.aborted)useCrashWatch.setState({note:"Alert check unavailable"})}finally{c.width=c.height=0;busy=false}
  };
  const t=setInterval(()=>void sample(),15000);useCrashWatch.setState({note:"Watching in this browser"});
  return()=>{clearInterval(t);abort.abort()}
 },[enabled,live,pattern]);
}
