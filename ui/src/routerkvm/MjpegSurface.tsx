import {useEffect,useRef,useState,type CSSProperties} from "react";
import {useNavigate} from "react-router";
import {useVideoStore} from "@hooks/stores";
import {VideoScreen,ScreenHeading} from "@components/VideoScreen";
import {useRouterKVMTransport} from "./transport";
import {useRouterKVMOcrImage} from "./ocr-frame";
import {useCrashWatchLoop} from "./crashWatch";
import HdmiAudio from "./HdmiAudio";
import LegacyMjpegSurface from "./LegacyMjpegSurface";
export default function MjpegSurface({style}:{style:CSSProperties}){
 const ref=useRef<HTMLCanvasElement>(null),nav=useNavigate();
 const paused=useRouterKVMTransport(s=>s.paused),local=useRouterKVMTransport(s=>s.localFrame);
 const [hidden,setHidden]=useState(document.hidden),[legacy,setLegacy]=useState(false),[retry,setRetry]=useState(0);
 useCrashWatchLoop(!paused&&!hidden);
 useEffect(()=>{const v=()=>setHidden(document.hidden),hide=()=>setHidden(true);document.addEventListener("visibilitychange",v);window.addEventListener("pagehide",hide);window.addEventListener("pageshow",v);return()=>{document.removeEventListener("visibilitychange",v);window.removeEventListener("pagehide",hide);window.removeEventListener("pageshow",v)}},[]);
 useEffect(()=>{
  if(legacy)return;
  const canvas=ref.current, update=useRouterKVMTransport.setState;
  update({transport:"WSS / Canvas",displayFPS:null,displayKbps:null,localFrame:false,status:paused||hidden?"paused":"connecting",fps:null,kbps:null});
  if(paused||hidden||!canvas)return;
  const draw=canvas.getContext("2d",{alpha:false});
  if(!draw||typeof WebSocket==="undefined"||typeof Worker==="undefined"||typeof createImageBitmap!=="function"){setLegacy(true);return}
  let off=false,lease="",ws: WebSocket|undefined,worker:Worker|undefined,id=0,bytes=0,start=performance.now(),frames=0,painted=false;
  const abort=new AbortController();
  const stop=(v:string)=>{if(v)void fetch("/flint/stop"+location.search,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({id:v}),keepalive:true}).catch(()=>{})};
  const reconnect=()=>{if(!off&&!id)id=window.setTimeout(()=>setRetry(n=>n+1),1200)};
  const fail=()=>{if(off)return;if(new URLSearchParams(location.search).has("slot")||new URLSearchParams(location.search).has("monitor"))reconnect();else setLegacy(true)};
  (async()=>{
   const r=await fetch("/flint/open"+location.search,{method:"POST"});if(r.status===401){if(!off)void nav("/login-local?reason=session_expired");return}if(!r.ok)throw Error();
   const {id:token}=await r.json();if(off){stop(token);return}lease=token;
   worker=new Worker(new URL("./jpeg.worker.ts",import.meta.url),{type:"module"});worker.onerror=fail;
   const sourceQuery=new URLSearchParams(location.search);sourceQuery.set("id",lease);ws=new WebSocket("wss://"+location.host+"/flint/video.ws?"+sourceQuery);ws.binaryType="arraybuffer";
   const credit=()=>{if(!off&&ws?.readyState===WebSocket.OPEN)ws.send(new Uint8Array([1]))};
   ws.onopen=credit; ws.onclose=()=>{if(!off){if(painted)reconnect();else fail()}};
   ws.onmessage=e=>{const b=e.data;if(!(b instanceof ArrayBuffer)||b.byteLength<28||b.byteLength>4200024||new DataView(b).getUint32(0)!==0x524b5631){fail();return}bytes+=b.byteLength-24;worker?.postMessage(b,[b])};
   worker.onmessage=(e:MessageEvent<ImageBitmap|null>)=>{const bmp=e.data;if(!bmp){fail();return}if(off){bmp.close();return}
    canvas.dataset.painted="true";const w=bmp.width,h=bmp.height;if(canvas.width!==w||canvas.height!==h){canvas.width=w;canvas.height=h}
    draw.drawImage(bmp,0,0);bmp.close();painted=true;
    const video=useVideoStore.getState();if(w!==video.width||h!==video.height)video.setSize(w,h);
    if(video.clientWidth!==canvas.clientWidth||video.clientHeight!==canvas.clientHeight)video.setClientSize(canvas.clientWidth,canvas.clientHeight);
    useRouterKVMOcrImage.setState({image:canvas});
    frames++;const now=performance.now(),elapsed=now-start;
    if(elapsed>=1000){update({displayFPS:frames*1000/elapsed,displayKbps:bytes*8/elapsed});frames=0;bytes=0;start=now}
    update({localFrame:true,status:"streaming"});credit()
   };
  })().catch(reconnect);
  let lastSample:{n:number,b:number,t:number}|undefined;const poll=window.setInterval(async()=>{try{const r=await fetch("/flint/status"+location.search,{signal:abort.signal,cache:"no-store"});if(!r.ok||off)return;const s=await r.json();const t=performance.now(),previous=lastSample;lastSample={n:s.frames,b:s.bytes,t};if(!off)update({fps:previous?Math.max(0,1000*(s.frames-previous.n)/(t-previous.t)):null,kbps:previous?Math.max(0,8*(s.bytes-previous.b)/(t-previous.t)):null,status:s.state,localFrame:painted&&s.state==="streaming",viewers:s.viewers,frames:s.frames,frameAge:s.age_ms<0?null:s.age_ms})}catch{/* cancellation */}},2000);
  return()=>{off=true;clearTimeout(id);clearInterval(poll);abort.abort();worker?.terminate();ws?.close();stop(lease);useRouterKVMOcrImage.setState({image:null})}
 },[paused,hidden,legacy,retry,nav]);
 if(legacy)return <><LegacyMjpegSurface style={style}/>{!paused&&!hidden&&<HdmiAudio/>}</>;
 return <>{!paused&&!hidden&&<canvas ref={ref} data-testid="flint-hdmi" aria-label="Live HDMI video" style={style} className="h-full w-full object-contain"/>}{!paused&&!hidden&&<HdmiAudio/>}{!local&&<div className="absolute inset-0"><VideoScreen><ScreenHeading large busy={!paused&&!hidden} title={paused?"Video paused":"Waiting for HDMI"} description="Original JPEG frames are decoded in your browser."/></VideoScreen></div>}</>;
}
