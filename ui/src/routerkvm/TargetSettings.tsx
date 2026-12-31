import {useRouterKVMTransport} from "./transport";
import {currentTarget} from "./target-selection";
import {useEffect,useState} from "react";
type Binding={controller?:string;path:string;interface:string;vidpid:string;serial?:string};
type Candidate=Binding&{kind:string};type Monitor={id:string;name:string;capture:Binding};
type Target={singleScreenPointer?:boolean;id:string;name:string;wakeMac?:string;hid?:Binding;monitors:Monitor[];replaces?:string;temporary?:boolean};
type Registry={version:number;revision:number;profiles:Target[]};
const cls="rounded border border-line bg-surface px-2 py-1 text-sm text-ink";
const key=(b?:Binding)=>b?b.path+":"+b.interface+" "+b.vidpid+" "+(b.serial??""):"";
const getBinding=(x:Candidate):Binding=>({controller:x.controller,path:x.path,interface:x.interface,vidpid:x.vidpid,serial:x.serial});
function Pair({kind,value,inventory,set}:{kind:string;value?:Binding;inventory:Candidate[];set:(v?:Binding)=>void}){
 const options=inventory.filter(x=>x.kind===kind);
 return <select aria-label={kind+" hardware port"} className={cls} value={key(value)} onChange={e=>{const x=options.find(b=>key(b)===e.target.value);set(x?getBinding(x):undefined)}}>
 <option value="">Not paired</option>{value&&!options.some(x=>key(x)===key(value))&&<option value={key(value)}>Disconnected: {key(value)}</option>}
 {options.map(b=><option key={key(b)} value={key(b)}>{key(b)}</option>)}</select>;
}
function Fleet({registry}:{registry:Registry}){
 const [enabled,on]=useState(false),[images,put]=useState<Record<string,string>>({});
 useEffect(()=>{if(!enabled)return;let off=false;const c=new AbortController();let urls:string[]=[];let timer=0;
 const run=async()=>{if(off)return;if(!document.hidden){const rows=registry.profiles.filter(p=>!registry.profiles.some(t=>t.replaces===p.id)).flatMap(p=>p.monitors.map(m=>({slot:p.id,monitor:m.id}))).slice(0,4);const fresh:string[]=[];const entries=await Promise.all(rows.map(async x=>{const id=x.slot+"/"+x.monitor;try{const r=await fetch("/flint/screenshot.jpg?"+new URLSearchParams(x),{signal:c.signal,cache:"no-store"});if(!r.ok||off)return [id,""];const u=URL.createObjectURL(await r.blob());fresh.push(u);return [id,u]}catch{return [id,""]}}));if(off){fresh.forEach(URL.revokeObjectURL);return}const old=urls;urls=fresh;put(Object.fromEntries(entries));old.forEach(URL.revokeObjectURL)}if(!off)timer=window.setTimeout(()=>void run(),1000)};void run();return()=>{off=true;c.abort();clearTimeout(timer);urls.forEach(URL.revokeObjectURL);put({})}},[enabled,registry]);
 return <div><label><input type="checkbox" checked={enabled} onChange={e=>on(e.target.checked)}/> View-only fleet previews (first four monitors, up to 1 fps)</label>{enabled&&<div className="grid gap-2 sm:grid-cols-2">{Object.entries(images).map(([id,u])=><a key={id} href={"/?"+new URLSearchParams({slot:id.split("/")[0],monitor:id.split("/")[1]})}>{u?<img alt={id} src={u}/>:<span>No fresh frame</span>}<small>{id}</small></a>)}</div>}</div>
}
export default function TargetSettings(){
 const [plan,showPlan]=useState<{slot:string;mac:string;hostname:string}[]|null>(null);
 const [reg,setReg]=useState<Registry|null>(null),[inv,setInv]=useState<Candidate[]>([]),[busy,setBusy]=useState(false),[msg,note]=useState(""),[focus,select]=useState("default");
 async function load(){try{const [rs,di]=await Promise.all(["/routerkvm/targets","/routerkvm/usb-inventory"].map(p=>fetch(p,{cache:"no-store"})));if(!rs.ok||!di.ok)throw Error("Target list unavailable");setReg(await rs.json());setInv(await di.json());note("")}catch(e){note(String(e))}}
 useEffect(()=>{void load()},[]);if(!reg)return <p>{msg||"Loading targets…"}</p>;
 const p=reg.profiles.find(x=>x.id===focus)??reg.profiles[0];
 function edit(t:Target){if(!t.hid||t.monitors.length!==1||t.monitors[0].id!=="primary")t={...t,singleScreenPointer:false};setReg(r=>r?{...r,profiles:r.profiles.map(x=>x.id===t.id?t:x)}:r)}
 async function save(){setBusy(true);try{const r=await fetch("/routerkvm/targets",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(reg)});if(!r.ok)throw Error((await r.json()).error??"Could not save");setReg(await r.json());note("Targets saved")}catch(e){note(String(e))}finally{setBusy(false)}}
 function add(temp:boolean,template?:Target){const id=(temp?"temp-":"host-")+crypto.randomUUID().slice(0,8);setReg(r=>r?{...r,profiles:[...r.profiles,{id,name:template?"Guest on "+template.name:temp?"Temporary target":"New target",temporary:temp,replaces:template?.id,monitors:template?.monitors.map(x=>({...x}))??[],hid:template?.hid}]}:r);select(id)}
 return <details className="rounded border border-line p-3 text-sm"><summary className="cursor-pointer font-semibold">Targets and monitors</summary>
 <p className="my-2">Pair by physical USB port, not by device number. Pause open views before changing USB pairing. Temporary profiles disappear on application restart.</p>
 <button type="button" className={cls} onClick={()=>{useRouterKVMTransport.getState().setPaused(true);note("This tab is paused. Close other active previews before re-pairing.")}}>Pause this tab for pairing</button>
 <div className="flex flex-wrap gap-2"><select aria-label="Target" value={p.id} className={cls} onChange={e=>select(e.target.value)}>{reg.profiles.map(x=><option value={x.id} key={x.id}>{x.name} ({x.id})</option>)}</select><button type="button" className={cls} onClick={()=>add(false)}>Add target</button><button type="button" className={cls} onClick={()=>add(true)}>Temporary target</button></div>
 <div className="my-3 grid gap-2">{!p.temporary&&!reg.profiles.some(t=>t.replaces===p.id)&&<button type="button" className={cls} onClick={()=>add(true,p)}>Use these ports temporarily for another computer</button>}{reg.profiles.some(t=>t.replaces===p.id)&&<p>This profile is parked; remove its temporary replacement to resume it.</p>}{p.replaces&&<p>Temporary replacement for {p.replaces}. Removing it restores the saved pairing. Power actions use the temporary profile, not the parked host.</p>}<label>Name <input className={cls} value={p.name} onChange={e=>edit({...p,name:e.target.value})}/></label>
 <label>Wake-on-LAN MAC <input className={cls} placeholder="Optional" value={p.wakeMac??""} onChange={e=>edit({...p,wakeMac:e.target.value})}/></label>
 <label>Keyboard/mouse bridge <Pair kind="serial-candidate" value={p.hid} inventory={inv} set={hid=>edit({...p,hid,singleScreenPointer:false})}/></label>
 <label><input type="checkbox" checked={!!p.singleScreenPointer} disabled={!p.hid||p.monitors.length!==1||p.monitors[0].id!=="primary"} onChange={e=>edit({...p,singleScreenPointer:e.target.checked})}/> I verified this is the target’s only display. Allow absolute pointer coordinates on its paired primary capture.</label>
 {p.monitors.map((m,i)=><div className="flex flex-wrap items-center gap-2" key={m.id}><input className={cls} aria-label="Monitor name" value={m.name} onChange={e=>edit({...p,monitors:p.monitors.map((x,k)=>k===i?{...x,name:e.target.value}:x)})}/><Pair kind="capture" value={m.capture} inventory={inv} set={capture=>edit({...p,singleScreenPointer:false,monitors:capture?p.monitors.map((x,k)=>k===i?{...x,capture}:x):p.monitors.filter((_,k)=>k!==i)})}/><a href={"/?"+new URLSearchParams({slot:p.id,monitor:m.id})}>View</a></div>)}
 <label>Add monitor <Pair kind="capture" inventory={inv} set={capture=>{if(capture)edit({...p,monitors:[...p.monitors,{id:p.monitors.some(x=>x.id==="primary")?"screen-"+crypto.randomUUID().slice(0,8):"primary",name:"Monitor "+(p.monitors.length+1),capture}]})}}/></label>
 </div><div className="flex gap-2"><button type="button" disabled={busy} className={cls} onClick={()=>void save()}>Save profiles</button><button type="button" className={cls} onClick={()=>void load()}>Reload / discard edits</button>
 {p.id!=="default"&&<button type="button" className={cls} onClick={()=>{setReg({...reg,profiles:reg.profiles.filter(x=>x.id!==p.id)});select("default")}}>Remove target</button>}</div><p role="status">{msg}</p>
 <details className="my-3" onToggle={e=>{if(e.currentTarget.open)void fetch("/routerkvm/target-address-plan",{cache:"no-store"}).then(async r=>{if(r.ok)showPlan((await r.json()).endpoints)}).catch(()=>{})}}><summary>Dedicated LAN addresses (preview only)</summary><p>Proposed local device identities for saved targets. No interface or DHCP lease is created, and no router settings change.</p>{plan?.map(e=><div key={e.slot}>{e.slot}: {e.hostname} · {e.mac}</div>)}</details>
 <Fleet registry={reg}/></details>
}

export function TargetSwitcher(){
 const [profiles,set]=useState<Target[]>([]);
 useEffect(()=>{const c=new AbortController();void fetch("/routerkvm/targets",{signal:c.signal,cache:"no-store"}).then(async r=>{if(r.ok)set((await r.json() as Registry).profiles)}).catch(()=>{});return()=>c.abort()},[]);
 const opts=profiles.filter(p=>!profiles.some(t=>t.replaces===p.id)).flatMap(p=>p.monitors.map(m=>({slot:p.id,monitor:m.id,label:p.name+" / "+m.name})));
 if(opts.length===0)return null;const p=currentTarget(),val=p.slot+"/"+p.monitor;
 return <select aria-label="Viewing target and monitor" className="max-w-36 rounded border border-line bg-surface px-1 text-xs text-ink" value={val} onChange={e=>{const [slot,monitor]=e.target.value.split("/");location.assign("/?"+new URLSearchParams({slot,monitor}))}}>{!opts.some(x=>x.slot+"/"+x.monitor===val)&&<option value={val}>Choose paired monitor</option>}{opts.map(x=><option key={x.slot+"/"+x.monitor} value={x.slot+"/"+x.monitor}>{x.label}</option>)}</select>;
}
