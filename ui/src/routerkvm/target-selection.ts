// Each tab owns its selection. A bare internal settings link or a close-button
// redirect MUST NOT silently select a different host. A malformed explicit
// selector remains invalid (never replaced with the previous/default slot).
let tabMemory:string|null=null;
export function clearTargetSelection(){tabMemory=null;try{sessionStorage.removeItem(selectionKey)}catch{/* optional */}}
export const selectionKey="routerkvm-view-selection";
// A bare URL on a dedicated IP already identifies its KVM. Never guess the
// legacy "default" slot on a secondary listener or reuse another slot's tab state.
export function bindConsoleTarget(slot:string,monitor:string,search:string):boolean{
 const q=new URLSearchParams(search);
 if(q.has("slot")!==q.has("monitor"))return false;
 if(q.has("slot") && (q.getAll("slot").length!==1||q.get("slot")!==slot))return false;
 if(q.has("monitor")&&(q.getAll("monitor").length!==1||!q.get("monitor")))return false;
 let previous=tabMemory;try{previous=sessionStorage.getItem(selectionKey)??previous}catch{/* optional */}
 const stored=parseTarget("",previous);
 const selected={slot,monitor:q.get("monitor")||(stored.slot===slot&&stored.monitor?stored.monitor:monitor)};
 tabMemory=JSON.stringify(selected);
 try{sessionStorage.setItem(selectionKey,tabMemory)}catch{/* optional */}
 return true;
}
export function parseTarget(search:string,previous?:string|null):{slot:string;monitor:string}{
 const q=new URLSearchParams(search);if(q.has("slot")||q.has("monitor")){
 return {slot:q.getAll("slot").length===1?q.get("slot")!:"",monitor:q.getAll("monitor").length===1?q.get("monitor")!:""};
 }
 try{const p=JSON.parse(previous??"null");if(p&&typeof p.slot==="string"&&typeof p.monitor==="string")return {slot:p.slot,monitor:p.monitor}}catch{/* optional */}
 return {slot:"default",monitor:"primary"};
}
export function currentTarget():{slot:string;monitor:string}{
 let prev=tabMemory;try{prev=sessionStorage.getItem(selectionKey)??tabMemory}catch{/* optional */}
 const p=parseTarget(location.search,prev);
 tabMemory=JSON.stringify(p);try{sessionStorage.setItem(selectionKey,tabMemory)}catch{/* optional */}
 return p;
}
export function targetURL(path:string){const url=new URL(path,location.origin);const p=currentTarget();url.searchParams.set("slot",p.slot);url.searchParams.set("monitor",p.monitor);return url.pathname+url.search;}
export function targetNavigation(path:string){const p=currentTarget();if(p.slot==="default"&&p.monitor==="primary")return path;
 const [before,hash]=path.split("#",2);const [raw,query]=before.split("?",2);const q=new URLSearchParams(query);
 if(!q.has("slot")&&!q.has("monitor")){q.set("slot",p.slot);q.set("monitor",p.monitor)}
 return raw+"?"+q+(hash===undefined?"":"#"+hash);
}
