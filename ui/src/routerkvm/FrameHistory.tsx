import {targetURL} from "./target-selection";
import {useEffect,useState} from "react";
import {useCrashWatch} from "./crashWatch";
import {Button} from "@components/Button";
type State={armed:boolean;bytes:number;frames:{at:number;id:number}[]|null};
const endpoint=(extra:Record<string,string>)=>{const q=new URLSearchParams();for(const [k,v]of Object.entries(extra))q.set(k,v);return targetURL("/flint/replay?"+q)};
export default function FrameHistory(){
 const alerts=useCrashWatch();
 const [s,set]=useState<State>({armed:false,bytes:0,frames:[]}),[id,select]=useState(0),[msg,info]=useState("");
 const refresh=async(signal?:AbortSignal)=>{const r=await fetch(endpoint({}),{signal,cache:"no-store"});if(!r.ok)throw Error();const v=await r.json();if(!signal?.aborted)set(v)};
 useEffect(()=>{const a=new AbortController();const poll=()=>void refresh(a.signal).catch(()=>{});poll();const t=setInterval(poll,2500);return()=>{a.abort();clearInterval(t)}},[]);
 const action=async(v:string)=>{try{const r=await fetch(endpoint({action:v}),{method:"POST"});if(!r.ok)throw Error();select(0);info("");await refresh()}catch{info("Recorder unavailable for this source or session.")}};
 const frames=s.frames??[],chosen=frames.find(f=>f.id===id)??frames.at(-1);
 return <details className="p-2"><summary>Recent HDMI frames</summary>
 <p className="my-2 text-sm">Off by default. Arming keeps this capture active for up to 10 minutes, even if the viewer closes. Only the last minute is held in RAM (8 MiB limit). Logout, expiry or Clear discards it.</p>
 <Button theme="light" size="SM" text={s.armed?"Disarm and clear":"Arm for 10 minutes"} onClick={()=>void action(s.armed?"clear":"arm")}/>
 {s.armed&&<p>{frames.length} frames · {(s.bytes/1048576).toFixed(1)} MiB</p>}{msg&&<p>{msg}</p>}
 {s.armed&&chosen&&<><label>Review frame <input type="range" min="0" max={frames.length-1} value={frames.indexOf(chosen)} onChange={e=>select(frames[Number(e.target.value)].id)}/></label>
 <div>{new Date(chosen.at).toLocaleTimeString()}</div><img alt="Selected recent HDMI frame" src={endpoint({frame:String(chosen.id)})}/></>}
 <fieldset className="mt-3"><label><input type="checkbox" checked={alerts.enabled} onChange={e=>useCrashWatch.setState({enabled:e.target.checked,note:e.target.checked?"Watching in this browser":"Off"})}/> Browser crash/stalled-stream alerts</label>
 <p>Only while this browser is open and visible. OCR stays here; only a fixed event type is sent to the configured MQTT integration. No frames, phrases or recognized text leave in alerts. A stalled stream is not proof the computer crashed.</p>
 {alerts.enabled&&<><label>Match phrases (one per line)<textarea value={alerts.pattern} maxLength={808} onChange={e=>useCrashWatch.setState({pattern:e.target.value})}/></label><p>{alerts.note}</p></>}</fieldset>
 </details>
}
