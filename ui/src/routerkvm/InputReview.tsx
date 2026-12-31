import {useEffect,useState} from "react";
type Pending={id:string;slot:string;tokenId:string;summary:string};
export default function InputReview({slot}:{slot:string}){
 const [p,setP]=useState<Pending|null>(null);
 useEffect(()=>{const c=new AbortController();let busy=false;const tick=async()=>{if(busy||document.hidden)return;busy=true;try{const r=await fetch("/routerkvm/hid/review?slot="+encodeURIComponent(slot),{cache:"no-store",signal:c.signal});if(!c.signal.aborted)setP(r.ok?await r.json():null)}catch{if(!c.signal.aborted)setP(null)}finally{busy=false}};void tick();const t=setInterval(()=>void tick(),1500);return()=>{c.abort();clearInterval(t)}},[slot]);
 if(!p||p.slot!==slot)return null;
 const decide=async(accept:boolean)=>{const id=p.id;setP(null);await fetch("/routerkvm/hid/review?slot="+encodeURIComponent(slot),{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({id,accept})}).catch(()=>{})};
 return <div role="alert" className="absolute left-2 top-2 z-50 max-w-sm rounded bg-black/90 p-2 text-white"><strong>Agent requests one input</strong><p>{p.summary} on {slot}</p><small>Token {p.tokenId}</small><div><button onClick={()=>void decide(false)}>Reject</button>{" · "}<button onClick={()=>void decide(true)}>Allow this action once</button></div></div>
}
