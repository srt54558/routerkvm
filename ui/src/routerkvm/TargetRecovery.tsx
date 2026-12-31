import {useEffect,useState} from "react";
import {Button} from "@components/Button";
import {SettingsItem} from "@components/SettingsItem";
import {SettingsSection} from "@components/SettingsSection";
type C={enabled:boolean;kind:string;endpoint:string;entity:string;token:string;topic:string};
const blank:C={enabled:false,kind:"homeassistant",endpoint:"",entity:"",token:"",topic:""};
export function TargetRecovery(){
 const [slot,slotSet]=useState("default"),[c,set]=useState<C>(blank),[open,show]=useState(false),[busy,wait]=useState(false),[msg,note]=useState(""),[presence,seen]=useState("unknown"),[chain,chainSet]=useState(""),[hasToken,remember]=useState(false);
 const url=(op:string)=>"/routerkvm/integrations/"+op+"?target="+encodeURIComponent(slot);
 const post=(op:string,p:unknown)=>fetch(url(op),{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(p)});
 useEffect(()=>{if(!open)return;const ac=new AbortController();let alive=true;const get=()=>fetch(url("presence"),{signal:ac.signal,cache:"no-store"}).then(r=>r.ok?r.json():{}).then(d=>{if(alive)seen(d.state||"unknown")}).catch(()=>{});void get();let timer=setInterval(get,10000);
 fetch(url("power/config"),{signal:ac.signal,cache:"no-store"}).then(async r=>{if(!r.ok)throw Error(await r.text());const v=await r.json();if(alive){set({...blank,...v.config,token:""});remember(!!v.hasToken)}}).catch(e=>{if(alive){set(blank);remember(false);note(String(e))}});return()=>{alive=false;ac.abort();clearInterval(timer)}},[slot,open]);
 const op=async(f:()=>Promise<void>)=>{wait(true);try{await f()}catch(e){note(String(e))}finally{wait(false)}};
 const doPower=async(action:string)=>{let r=await post("power/prepare",{action});if(!r.ok)throw Error(await r.text());const v=await r.json();const confirm=window.prompt("This acts on the external power switch, not the RouterKVM service. Power off may lose unsaved data. Type: "+v.confirm);if(confirm!==v.confirm){note("Cancelled");return};r=await post("power/execute",{action,challenge:v.challenge,confirm});if(!r.ok)throw Error(await r.text());note("Command submitted; actual power state is unverified.")};
 return <SettingsSection><SettingsItem title="Target recovery" description="Optional external power and iPXE; never changes router DHCP."><Button text={open?"Close":"Configure"} onClick={()=>show(!open)}/></SettingsItem>{open&&<div className="space-y-3 p-4"><label>Target slot <input value={slot} maxLength={32} disabled={busy} onChange={e=>{slotSet(e.target.value);seen("unknown");set(blank);note("")}}/></label><p>Presence: {presence}. No recent evidence means unknown, not powered off.</p>
 {presence!=="online"&&<Button disabled={busy} text="Wake configured target" onClick={()=>void op(async()=>{let r=await post("wake",{});if(!r.ok)throw Error(await r.text());note("Wake packet submitted, not confirmation of power.")})}/>}
 <p>Attach only a dedicated target power switch. Never map this router's supply.</p>
 <label><input type="checkbox" checked={c.enabled} onChange={e=>set({...c,enabled:e.target.checked})}/> Enable target power control</label>
 <select value={c.kind} onChange={e=>set({...blank,kind:e.target.value,enabled:c.enabled})}><option value="homeassistant">Home Assistant switch</option><option value="https">HTTPS action</option><option value="mqtt">MQTT action topic</option></select>
 {(c.kind==="mqtt"?["topic"] as const:c.kind==="homeassistant"?["endpoint","entity","token"] as const:["endpoint","token"] as const).map(k=><label key={k} className="block">{k==="token"&&hasToken?"Token (blank keeps existing)":k}<input value={c[k]} type={k==="token"?"password":"text"} onChange={e=>set({...c,[k]:e.target.value})}/></label>)}
 <Button disabled={busy} text="Save power mapping" onClick={()=>void op(async()=>{if(!window.confirm("Bind this external switch to "+slot+"? Verify this is not the router's supply."))return;let r=await post("power/config",{config:c,keepToken:hasToken&&!c.token&&c.kind!=="mqtt",confirmTarget:slot});if(!r.ok)throw Error(await r.text());remember(!!c.token||(hasToken&&c.kind!=="mqtt"));set({...c,token:""});note("Saved. No power command sent.")})}/>
 {c.enabled&&(["on","off"] as const).map(a=><Button key={a} disabled={busy} text={"Power "+a+"…"} onClick={()=>void op(()=>doPower(a))}/>)}
 <label className="block">Trusted LAN HTTPS iPXE chain URL <input value={chain} onChange={e=>chainSet(e.target.value)} placeholder="https://192.168.1.5/boot/rescue.ipxe"/></label>
 <Button disabled={busy||!chain} text="Download iPXE chain file" onClick={()=>void op(async()=>{const r=await fetch(url("pxe")+"&chain="+encodeURIComponent(chain),{method:"POST"});if(!r.ok)throw Error(await r.text());const b=URL.createObjectURL(await r.blob()),a=document.createElement("a");a.href=b;a.download=slot+".ipxe";a.click();setTimeout(()=>URL.revokeObjectURL(b),1000);note("Downloaded. No boot, DHCP or TFTP changes.")})}/><p>{msg}</p></div>}</SettingsSection>;
}
