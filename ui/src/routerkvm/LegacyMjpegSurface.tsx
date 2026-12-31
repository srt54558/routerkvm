import { useCallback, useEffect, useRef, useState, type CSSProperties } from "react";
import { useRouterKVMOcrImage } from "./ocr-frame";
import { useNavigate } from "react-router";
import { useVideoStore } from "@hooks/stores";
import { VideoScreen,ScreenHeading } from "@components/VideoScreen";
import { useRouterKVMTransport } from "./transport";

// Only the media element changes: released frames travel as original JPEG bytes
// and are decoded by the client inside the real upstream console's video stage.
export default function MjpegSurface({style}:{style:CSSProperties}){
 const ref=useRef<HTMLImageElement>(null), nav=useNavigate();
 const attachImage = useCallback((image: HTMLImageElement | null) => {
   ref.current = image;
   useRouterKVMOcrImage.setState({ image });
 }, []);
 const paused=useRouterKVMTransport(s=>s.paused), state=useRouterKVMTransport(s=>s.status), local=useRouterKVMTransport(s=>s.localFrame);
 const [hidden,setHidden]=useState(document.hidden),[attempt,retry]=useState(0),[viewId,setViewId]=useState("");
 const live=!hidden&&!paused, update=useRouterKVMTransport.setState;
 useEffect(()=>{const change=()=>setHidden(document.hidden),hide=()=>setHidden(true);document.addEventListener("visibilitychange",change);window.addEventListener("pageshow",change);window.addEventListener("pagehide",hide);return()=>{document.removeEventListener("visibilitychange",change);window.removeEventListener("pageshow",change);window.removeEventListener("pagehide",hide);};},[]);
 useEffect(()=>{setViewId("");update({transport:"Multipart JPEG",displayFPS:null,displayKbps:null,localFrame:false,status:live?"connecting":"paused",fps:null,kbps:null});if(!live)return;
 let off=false,lease="",retryTimer:ReturnType<typeof setTimeout>|undefined;
 const stop=(id:string)=>{if(id)void fetch("/flint/stop"+location.search,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({id}),keepalive:true}).catch(()=>{});};
 void fetch("/flint/open"+location.search,{method:"POST"}).then(async r=>{if(r.status===401){void nav("/login-local?reason=session_expired");return;}if(!r.ok)throw Error();const {id}=await r.json();if(off){stop(id);return;}lease=id;setViewId(id);}).catch(()=>{if(!off)retryTimer=setTimeout(()=>retry(v=>v+1),1800);});
 const c=new AbortController();let prev:{frames:number;bytes:number;at:number}|undefined;
 const poll=async()=>{try{const r=await fetch("/flint/status"+location.search,{cache:"no-store",signal:c.signal});if(r.status===401){if(!off)void nav("/login-local?reason=session_expired");return;}if(!r.ok)throw Error();const v=await r.json();if(off)return;
   const at=performance.now(),delta=prev?Math.max(1,at-prev.at):0,img=ref.current,ready=!!(img?.naturalWidth&&img?.naturalHeight);
   update({status:v.state,localFrame:ready,fps:prev?Math.max(0,(v.frames-prev.frames)*1000/delta):null,kbps:prev&&Number.isFinite(v.bytes)?Math.max(0,(v.bytes-prev.bytes)*8/delta):null,viewers:v.viewers,frames:v.frames,frameAge:v.age_ms>=0?v.age_ms:null});
   prev={frames:v.frames,bytes:v.bytes,at};const video=useVideoStore.getState();if(img&&ready){if(video.width!==img.naturalWidth||video.height!==img.naturalHeight)video.setSize(img.naturalWidth,img.naturalHeight);if(video.clientWidth!==img.clientWidth||video.clientHeight!==img.clientHeight)video.setClientSize(img.clientWidth,img.clientHeight);}
 }catch{if(!off)update({status:"capture-offline",localFrame:false})}};
 void poll();const t=setInterval(()=>void poll(),2000);return()=>{off=true;if(retryTimer)clearTimeout(retryTimer);clearInterval(t);c.abort();stop(lease);};
 },[live,attempt,nav,update]);
 const timer=useRef<ReturnType<typeof setTimeout>|undefined>(undefined);useEffect(()=>()=>{if(timer.current)clearTimeout(timer.current)},[live,attempt]);
 const active=live&&state==="streaming"&&local;
 return <>{live&&viewId&&<img key={viewId} ref={attachImage} data-testid="flint-hdmi" src={"/flint/video.mjpeg?"+new URLSearchParams([...new URLSearchParams(location.search),["id",viewId]])} alt="Live HDMI video" draggable={false} style={style} className="h-full w-full object-contain" onLoad={e=>update({localFrame:e.currentTarget.naturalWidth>0})} onError={()=>{update({localFrame:false});if(timer.current)clearTimeout(timer.current);timer.current=setTimeout(()=>retry(v=>v+1),1800)}}/>}
 {!active&&<div className="absolute inset-0"><VideoScreen><ScreenHeading large busy={live} title={paused?"Video paused":state==="device-busy"?"Capture device is busy":"Waiting for HDMI"} description={paused?"Resume video to reopen HDMI capture.":"The capture device opens on demand. Streaming resumes when a signal is available."}/></VideoScreen></div>}</>;
}
