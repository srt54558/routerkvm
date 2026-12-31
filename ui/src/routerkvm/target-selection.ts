// A target is selected per tab. Never infer a slot from an HDMI image, device
// display name or connected-device index. Settings read back the same tab's
// last explicit console location rather than changing another browser's slot.
export function currentTarget():{slot:string;monitor:string}{
 const q=new URLSearchParams(location.search);
 if(location.pathname==="/" || q.has("slot") || q.has("monitor")){
 const pair=q.has("slot")||q.has("monitor")?{slot:q.get("slot")??"",monitor:q.get("monitor")??""}:{slot:"default",monitor:"primary"};
 try{sessionStorage.setItem("routerkvm-view-selection",JSON.stringify(pair))}catch{/* optional */}return pair;
 }
 try{const p=JSON.parse(sessionStorage.getItem("routerkvm-view-selection")??"null");if(p&&typeof p.slot==="string"&&typeof p.monitor==="string")return p}catch{/* optional */}
 return {slot:"default",monitor:"primary"};
}
export function targetURL(path:string){const url=new URL(path,location.origin);const p=currentTarget();url.searchParams.set("slot",p.slot);url.searchParams.set("monitor",p.monitor);return url.pathname+url.search;}
