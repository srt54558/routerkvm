import {useAudioPrefs} from "./AudioPreferences";
import {targetURL} from "./target-selection";
import {useEffect,useRef,useState} from "react";
// This is opt-in HDMI sound capture, never microphone/speaker injection.
export default function HdmiAudio(){
 const [on,setOn]=useState(false),[notice,setNotice]=useState("Listen to HDMI audio");
 const ac=useRef<AudioContext|null>(null);
 useEffect(()=>{
  if(!on||!ac.current)return;const ctx=ac.current;
  const gain=ctx.createGain();gain.connect(ctx.destination);
  let closed=false,lease="",ws:WebSocket|undefined,next=0;
  const stop=(id:string)=>{if(id)void fetch(targetURL("/flint/stop"),{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({id}),keepalive:true}).catch(()=>{})};
  const failed=()=>{if(!closed){setNotice("Audio unavailable · Retry");setOn(false)}};
  (async()=>{const r=await fetch(targetURL("/flint/open"),{method:"POST"});if(!r.ok)throw Error();const v=await r.json();if(closed){stop(v.id);return}lease=v.id;
   
   ws=new WebSocket("wss://"+location.host+targetURL("/flint/audio.ws?id="+encodeURIComponent(lease)));ws.binaryType="arraybuffer";
   ws.onclose=failed;ws.onerror=failed;
   ws.onmessage=e=>{if(closed||!(e.data instanceof ArrayBuffer)||e.data.byteLength!==3840)return;
    const now=ctx.currentTime;
    const prefs=useAudioPrefs.getState();gain.gain.setTargetAtTime(prefs.gain,now,.01);const offset=prefs.delay/1000;
    if(next-now>.12+offset)return;
    const a=ctx.createBuffer(2,960,48000),v=new DataView(e.data);
    for(let c=0;c<2;c++){const dst=a.getChannelData(c);for(let i=0;i<960;i++)dst[i]=v.getInt16(i*4+c*2,true)/32768}
    const s=ctx.createBufferSource();s.buffer=a;s.connect(gain);
    next=Math.max(next,now+.015+offset);s.start(next);next+=a.duration;setNotice("Mute HDMI audio")
   }
  })().catch(failed);
  return()=>{closed=true;ws?.close();stop(lease);if(ctx.state!=="closed")void ctx.close();if(ac.current===ctx)ac.current=null}
 },[on]);
 return <button type="button" aria-pressed={on} className="absolute bottom-1 right-1 z-10 rounded bg-black/70 px-2 py-1 text-xs text-white" onClick={()=>{if(on){setNotice("Listen to HDMI audio");setOn(false)}else{try{const c=new AudioContext();ac.current=c;void c.resume().catch(()=>{setOn(false);setNotice("Audio unavailable · Retry")});setNotice("Connecting audio…");setOn(true)}catch{setNotice("Audio unavailable")}}}}>{notice}</button>
}
