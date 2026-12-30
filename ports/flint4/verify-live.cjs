// Authenticated user-path verification: reads only the installed card, stores no
// video, screenshots, cookies or password. Chrome trusts only the SSH-fetched key.
const { chromium } = require("../../ui/node_modules/playwright");
const fs=require("node:fs"),path=require("node:path"),crypto=require("node:crypto");
const base=path.resolve(__dirname,"../../.."), addr="https://10.20.10.1:9443";
const password=fs.readFileSync(path.join(base,"Flint-access/password.txt"),"utf8").trim();
const cert=new crypto.X509Certificate(fs.readFileSync(path.join(base,"Flint-access/router-viewer.crt")));
const pin=crypto.createHash("sha256").update(cert.publicKey.export({type:"spki",format:"der"})).digest("base64");
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
const cp=require("node:child_process");
const probe=()=>{const out=cp.execFileSync("ssh",["-o","StrictHostKeyChecking=yes","-o","BatchMode=yes","router",`awk '/^cpu /{for(i=2;i<=9;i++)t+=$i;printf "total %.0f\\n",t;exit}' /proc/stat
for p in $(pidof jetkvm-flint ugreen-capture 2>/dev/null); do awk '{print "process",$1,$2,$14+$15}' "/proc/$p/stat"; awk '/^VmRSS:/{print "rss",$2}' "/proc/$p/status"; done`],{encoding:"utf8"});let total=0,rss=0,ticks=0,helpers=0;for(const line of out.trim().split("\n")){const a=line.split(/\s+/);if(a[0]==="total")total=+a[1];if(a[0]==="rss")rss+=+a[1];if(a[0]==="process"){ticks+=+a[3];if(a[2]==="(ugreen-capture)")helpers++;}}return{total,rss,ticks,helpers};};
(async()=>{const browser=await chromium.launch({executablePath:"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",headless:true,args:["--ignore-certificate-errors-spki-list="+pin]});
try{
 const ctx=await browser.newContext({viewport:{width:1280,height:800}}),page=await ctx.newPage();
 const blocked=new Set(), errors=[];
 await ctx.route("**/*",route=>{const u=new URL(route.request().url());if(u.origin!==addr){blocked.add(u.origin);return route.abort()};return route.continue()});
 page.on("pageerror",e=>errors.push(String(e.message).slice(0,200)));
 await page.goto(addr+"/",{waitUntil:"domcontentloaded"});await page.locator("input[name=password]").waitFor({timeout:20000});
 console.log("Upstream local login rendered",new URL(page.url()).pathname);
 if(await page.evaluate(()=>fetch("/flint/video.mjpeg").then(r=>r.status))!==401)throw Error("Anonymous stream unexpectedly allowed");
 await page.locator("input[name=password]").fill(password);await page.locator("button[type=submit]").click();
 const img=page.locator("[data-testid=flint-hdmi]");
 await img.waitFor({state:"attached",timeout:15000});
 const state=()=>page.evaluate(()=>fetch("/flint/status").then(r=>r.json()));
 for(let i=0;i<24;i++){const s=await state();const dims=await img.evaluate(el=>[el.naturalWidth,el.naturalHeight]);console.log("Live probe",JSON.stringify(s),dims);if(s.state==="streaming"&&dims[0]>0)break;if(i===23)throw Error("No browser-decoded HDMI frames");await sleep(1000)}
 const pix=()=>img.evaluate(el=>{const c=document.createElement("canvas");c.width=180;c.height=100;const k=c.getContext("2d");k.drawImage(el,0,0,c.width,c.height);const a=k.getImageData(0,0,c.width,c.height).data;let h=2166136261;for(const x of a)h=Math.imul(h^x,16777619);return h>>>0});
 const dims=await img.evaluate(el=>[el.naturalWidth,el.naturalHeight]);const before=probe(),start=await state(),t0=Date.now(),hashes=new Set();for(let i=0;i<20;i++){hashes.add(await pix());await sleep(500)};const end=await state(),after=probe();
 console.log("Active resources",JSON.stringify({helpers:after.helpers,sum_rss_kib_includes_shared:after.rss,viewer_processes_share_all_router_cpu_pct:(100*(after.ticks-before.ticks)/(after.total-before.total)).toFixed(2)}));
 console.log("Desktop actual image",dims,"measured fps",((end.frames-start.frames)*1000/(Date.now()-t0)).toFixed(1),"different reduced rendered frames",hashes.size);
 if(end.frames<=start.frames+2)throw Error("Not live");
 // Second authenticated consumer: share the same USB reader, then close one at a time.
 const second = await page.evaluate(async () => {const a=await fetch("/flint/open",{method:"POST"});const {id}=await a.json();const ctl=new AbortController();const r=await fetch("/flint/video.mjpeg?id="+id,{signal:ctl.signal});const reader=r.body.getReader();const first=await reader.read();window.__jetProof={id,reader,ctl};return !first.done;});if(!second)throw Error("Second viewer received no data");if((await state()).viewers!==2||probe().helpers!==1)throw Error("Did not share exactly one USB reader");
 await page.getByRole("button",{name:"Pause video"}).click();
 const expect=async(n)=>{for(let i=0;i<25;i++){const s=await state();if(s.viewers===n)return s;await sleep(180)};throw Error("Viewer count failed to settle to "+n)};
 await expect(1); await page.evaluate(async()=>{const {id,ctl,reader}=window.__jetProof;await fetch("/flint/stop",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({id})});ctl.abort();await reader.cancel().catch(()=>{});delete window.__jetProof;});
 const idle=await expect(0);await sleep(3500);const steady=await state(),idlep=probe();if(steady.viewers||steady.state!=="idle"||steady.frames!==idle.frames||idlep.helpers)throw Error("Idle capture remained active "+JSON.stringify([idle,steady,idlep]));console.log("Pause -> stable idle, zero helpers, no new frames",steady,"idle summed RSS KiB",idlep.rss);
 await page.setViewportSize({width:390,height:844});await page.getByRole("button",{name:"Resume video"}).click();
 await page.waitForFunction(()=>{const e=document.querySelector('[data-testid="flint-hdmi"]');return e&&e.naturalWidth>0},{},{timeout:15000});
 await page.getByRole("button",{name:"Expand",exact:true}).click();await page.getByRole("button",{name:"Exit expanded view"}).click();console.log("Narrow layout resumed and controls work",await state());
 await page.getByRole("button",{name:"Log out"}).click();await page.locator("input[name=password]").waitFor({timeout:8000});
 const loggedOut=await page.evaluate(()=>fetch("/flint/status").then(r=>r.status));if(loggedOut!==401)throw Error("Logout not enforced");
 if(errors.length||blocked.size)throw Error("Unexpected browser errors/external requests: "+JSON.stringify([errors,[...blocked]])); console.log("Logout revoked session; no console crashes/external network requests.");
} finally{await browser.close()}})().then(()=>process.exit(0)).catch(e=>{console.error(e.message);process.exit(1)});

