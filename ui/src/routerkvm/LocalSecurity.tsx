import { useState,useEffect } from "react";
type Result=Record<string,unknown>;
export async function securityRPC(method:string,params:Record<string,unknown>={}):Promise<unknown>{
 const r=await fetch("/flint/rpc",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({jsonrpc:"2.0",id:1,method,params})});const j=await r.json();if(!r.ok||j.error)throw new Error(j.error?.message??"Request failed");return j.result;
}
export function SecondFactorSettings(){
 const [enabled,E]=useState(false),[ready,R]=useState(false),[password,P]=useState(""),[code,C]=useState(""),[key,K]=useState(""),[path,Q]=useState(""),[codes,B]=useState<string[]>([]),[message,M]=useState(""),[busy,S]=useState(false);
 const refresh=async()=>{const v=await securityRPC("getSecondFactor") as Result;E(v.enabled===true);R(true)};
 useEffect(()=>{void refresh().catch(()=>M("Status unavailable"))},[]);
 const submit=async()=>{if(busy)return;S(true);M("");try{
 if(enabled){await securityRPC("disableSecondFactor",{password,code});M("Two-factor authentication disabled");B([])}
 else if(key){const v=await securityRPC("confirmSecondFactor",{code}) as Result;B(v.recoveryCodes as string[]);K("");Q("");M("Enabled. Save these single-use recovery codes offline now.")}
 else {const v=await securityRPC("beginSecondFactor",{password}) as Result;K(String(v.secret));Q(String(v.qrPath));M("Scan locally, then enter a code. Setup expires in five minutes.")}
 await refresh();
 }catch(e){M(e instanceof Error?e.message:"Update failed")}finally{P("");C("");S(false)}};
 return <details className="space-y-2 rounded-lg border p-3"><summary>Authenticator app (TOTP): {ready?(enabled?"enabled":"off"):"loading"}</summary>
 <p>Codes are checked on this router. An accurate clock is required. Recovery codes work once.</p>
 {key&&<><svg aria-label="Authenticator setup QR" width="172" height="172" viewBox="-12 -12 256 256" style={{background:"white"}}><path d={path} fill="black"/></svg><p>Manual setup key: <code>{key}</code></p></>}
 {!key&&<label>Confirm current password <input type="password" autoComplete="current-password" value={password} onChange={e=>P(e.target.value)}/></label>}
 {(enabled||key)&&<label>Authenticator or recovery code <input autoComplete="one-time-code" value={code} onChange={e=>C(e.target.value)}/></label>}
 <button type="button" disabled={!ready||busy} onClick={()=>void submit()}>{enabled?"Disable second factor":key?"Verify and enable":"Start setup"}</button>
 {message&&<p role="status">{message}</p>}{codes.length>0&&<><pre>{codes.join("\n")}</pre><button onClick={()=>B([])}>I saved the codes</button></>}</details>
}
type Token={id:string;name:string;role:string;scopes?:string[];slots?:string[]};
export function TokenPolicyEditor({tokens,refresh}:{tokens:Token[];refresh:()=>void}){
 const [id,I]=useState(""),[role,R]=useState("view"),[scopes,S]=useState("view"),[slots,L]=useState("default"),[pass,P]=useState(""),[msg,M]=useState("");const list=(s:string)=>s.split(",").map(x=>x.trim()).filter(Boolean);
 function select(id:string){I(id);const t=tokens.find(x=>x.id===id);R(t?.role??"view");S((t?.scopes??["view","diagnostics"]).join(","));L((t?.slots??["default"]).join(","));P("");M("")}
 return <details className="rounded-lg border p-3 space-y-3"><summary>Existing token permissions</summary>
 <p>Changes apply to this token without changing its secret. Full app authority never grants router administration. A wildcard target includes future profiles.</p>
 <label>Token <select value={id} onChange={e=>select(e.target.value)}><option value="">Select a token</option>{tokens.map(t=><option key={t.id} value={t.id}>{t.name}</option>)}</select></label>
 {id&&<><label>Role <select value={role} onChange={e=>R(e.target.value)}>{["view","control","admin"].map(x=><option key={x}>{x}</option>)}</select></label>
 <label>Scopes (comma-separated) <input value={scopes} onChange={e=>S(e.target.value)}/></label><p>view, diagnostics, input, media, power, settings, devices, integrations. Only admin may use * for all supported actions.</p>
 <label>Target slot IDs <input value={slots} onChange={e=>L(e.target.value)}/></label><label>Confirm password <input type="password" value={pass} onChange={e=>P(e.target.value)}/></label>
 <button onClick={async()=>{try{await securityRPC("setApiTokenPolicy",{id,role,scopes:list(scopes),slots:list(slots),password:pass});M("Saved");refresh()}catch(e){M(e instanceof Error?e.message:"Failed")}finally{P("")}}}>Apply permissions</button></>}{msg&&<p role="status">{msg}</p>}</details>
}
export function CommandAuditPanel(){
 const [log,L]=useState(""),[err,E]=useState(""),[paused,P]=useState<boolean|null>(null);
 async function get(){try{const [events,state]=await Promise.all([securityRPC("getCommandAudit"),securityRPC("getAgentInputPaused")]);L(JSON.stringify(events,null,2));P(state===true);E("")}catch{E("Audit unavailable")}}
 async function pause(b:boolean){try{await securityRPC("setAgentInputPaused",{paused:b});await get()}catch{E("Unable to change agent input state")}}
 return <details onToggle={e=>{if(e.currentTarget.open)void get()}} className="rounded-lg border p-3 space-y-2"><summary>Local command audit and agent input</summary>
 <p role="status">{paused===null?"Input status unknown":paused?"Agent input is paused.":"Agent input is allowed when a target is paired and the operator approves."}</p><button disabled={paused===true} onClick={()=>void pause(true)}>Pause all agent input</button> <button disabled={paused!==true} onClick={()=>void pause(false)}>Allow agent input</button>
 <p>Recent app operations, in memory. Parameters and captured contents are never stored.</p><button onClick={()=>void get()}>Read events</button> <button onClick={async()=>{if(!window.confirm("Clear the command audit?"))return;try{await securityRPC("clearCommandAudit",{confirm:true});await get()}catch{E("Unable to clear events")}}}>Clear events</button> <button disabled={!log} onClick={()=>{const u=URL.createObjectURL(new Blob([log],{type:"application/json"}));const a=document.createElement("a");a.href=u;a.download="routerkvm-audit.json";a.click();setTimeout(()=>URL.revokeObjectURL(u),5000)}}>Export JSON</button>{err&&<p role="alert">{err}</p>}<pre className="max-h-64 overflow-auto">{log}</pre></details>
}
