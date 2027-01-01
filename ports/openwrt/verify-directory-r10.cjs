// Production SPA in a real browser, restricted to in-memory fixture origins.
// No live device, USB bindings, credentials, DNS or DHCP changes are used.
const { chromium, webkit } = require("../../ui/node_modules/playwright");
const fs = require("node:fs"), path = require("node:path"), assert = require("node:assert/strict");
const root=path.resolve(__dirname,"../.."), output=path.join(root,".flint-build/ui-r10");
async function run(browser, w, old=false) {
 const base = old ? process.env.ROUTERKVM_BEFORE_STATIC : path.join(root,"static");
 if(!base) return;
 const ctx=await browser.newContext({viewport:{width:w,height:w<600?844:900},reducedMotion:"reduce",colorScheme:"light"});
 const page=await ctx.newPage(); page.setDefaultTimeout(7500); const origin="https://routerkvm.invalid";
 const errors=[];const track=[];page.on("pageerror",e=>errors.push(String(e)));
 let reg={version:1,revision:6,profiles:[{id:"default",name:"Studio PC",monitors:[]}]};
 let net={name:"Studio PC",slot:"default",hostname:"studio-pc",mac:"02:11:22:33:44:55",currentIP:"10.20.10.14",mode:"static",staticIP:"10.20.10.14",managementIP:"10.20.10.1",managementPort:9443,subnet:"10.20.10.0/24",pending:false};
 const reqs=[], dir=()=>reg.profiles.map(x=>({slot:x.id,name:x.name,mac:net.mac,ip:x.id==="default"?net.currentIP:"",fingerprint:"AB:CD:01"}));
 let onboarding=false,readyPolls=0,stale=false;
 await page.route("**/*",async route=>{
  const q=route.request(), u=new URL(q.url()), p=u.pathname; track.push(q.method()+" "+p);
  const j=(v,status=200)=>route.fulfill({status,json:v});
  if(u.origin!==origin) return route.abort();
  if(p==="/"||p.startsWith("/settings/"))return route.fulfill({path:path.join(base,"index.html")});
  if(p.startsWith("/static/")) {const f=path.join(base,p.substring(8));return fs.existsSync(f)?route.fulfill({path:f}):route.fulfill({status:404});}
  if(p==="/device/status")return j({isSetup:true});
  if(p==="/device")return j({name:"Studio PC"});
  if(p==="/flint/platform")return j({directoryMode:true,onboarding,platform:"openwrt"});
  if(p==="/routerkvm/consoles")return j(dir());
  if(p==="/routerkvm/targets"&&q.method()==="GET")return j(old?dir():reg);
  if(p==="/routerkvm/targets"&&q.method()==="POST"){const body=q.postDataJSON(); assert.equal(body.revision,reg.revision);reg={...body,revision:body.revision+1};return j(reg);}
  if(p==="/routerkvm/usb-inventory")return j([{kind:"capture",controller:"host",path:"1-3",interface:"1",vidpid:"1de1:f105"}]);
  if(p==="/routerkvm/network"){
   const slot=u.searchParams.get("slot");
   if(slot!=="default")return j({...net,mode:"dhcp",name:"Bench",slot,currentIP:"",staticIP:"",hostname:"bench"});
   if(q.method()==="GET"){if(net.pending&&++readyPolls>1)net={...net,ready:true,currentIP:"10.20.10.44"};return j(net);}
   const x=q.postDataJSON();reqs.push(x);
   if(stale){stale=false;return j({error:"Address changed in another session. Refresh and retry."},409);}
   assert.equal(x.expectedMode,net.mode);assert.equal(x.expectedStaticIP,net.staticIP);
   if(x.action==="confirm"){assert.ok(net.ready); net={...net,pending:false};}
   else if(x.action==="revert")net={...net,mode:"static",staticIP:"10.20.10.14",currentIP:"10.20.10.14",pending:false};
   else {readyPolls=0;net={...net,mode:x.mode,staticIP:x.staticIP,pending:true,ready:false,deadline:(Date.now()/1000|0)+120};}
   return j(net);
  }
  return route.fulfill({status:403,body:"Manager only"});
 });
 await page.goto(origin);
 await page.getByText("Studio PC",{exact:true}).first().waitFor();
 const shot=async name=>{ console.log("fixture",w,name); await page.waitForTimeout(500); await page.screenshot({path:path.join(output,(old?"before":"after")+"-"+w+"-"+name+".png")}); };
 await shot("directory");if(old){await ctx.close();return;}
 const button=n=>page.getByRole("button",{name:n,exact:true});
 await button("Manage Studio PC").click();
 await page.getByText("studio-pc",{exact:true}).waitFor();await shot("network");
 assert.equal(await page.getByLabel("Static IPv4",{exact:true}).inputValue(),"10.20.10.14");
 await page.getByLabel("Static IPv4",{exact:true}).fill("10.20.10.1");assert.ok(await button("Apply address").isDisabled());
 await page.getByLabel("Static IPv4",{exact:true}).fill("10.20.10.44");
 await button("Apply address").click();await button("Change address").waitFor();await shot("confirm");
 await button("Cancel").click();assert.equal(reqs.length,0);
 await button("Apply address").click();await button("Change address").click();await button("Keep new address").waitFor();
 assert.equal(await button("Keep new address").isDisabled(),true);
 await button("Keep new address").click({timeout:10000});await page.getByText("New address kept.",{exact:true}).waitFor();
 await page.getByLabel("Address assignment").click();await page.getByRole("option",{name:"Automatic (DHCP)"}).click();
 stale=true;await button("Apply address").click();await button("Change address").click();await page.getByText(/another session/).waitFor();
 await button("Apply address").click();await button("Change address").click();await button("Revert change").click();
 assert.equal(net.staticIP,"10.20.10.14");assert.equal(net.mac,"02:11:22:33:44:55");
 await page.goto(origin);await button("Add KVM").click();
 await page.getByLabel("KVM name").fill("Bench");await button("Continue").click();await shot("pairing");
 await button("Continue").click();await page.getByText("Review this KVM",{exact:true}).waitFor();await button("Add console").click();await page.getByText("bench",{exact:true}).waitFor();
 assert.equal(reg.profiles.length,2);assert.equal(reg.profiles[0].name,"Studio PC");assert.equal(reg.profiles[1].name,"Bench");
 await page.goto(origin);await button("Manage Bench").waitFor();assert.equal(await page.getByRole("link",{name:"Open Bench"}).count(),0);
 assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
 onboarding=true;await page.goto(origin);await page.getByText("Secure your manager",{exact:true}).waitFor();
 await page.getByRole("textbox",{name:/current password/i}).count();assert.ok(await page.locator("input[type=password]").count()>=3);
 assert.deepEqual(errors,[]);assert.ok(!track.some(s=>s.includes("video.ws")||s.includes("/flint/open")));
 await ctx.close();console.log("PASS",w,"directory, onboarding, recovery, identity, conflicts, validation, cancel/apply/confirm/revert and new DHCP target");
}
(async()=>{fs.mkdirSync(output,{recursive:true});for(const [engine,width] of [[chromium,1280],[webkit,390]]){if(process.env.PHONE_ONLY && width!==390)continue;const browser=await engine.launch(engine===chromium?{channel:"chrome",headless:true}:{executablePath:process.env.PW_WEBKIT_PATH});try{await run(browser,width,true);await run(browser,width);}finally{await browser.close();}}})().catch(err=>{console.error(err);process.exitCode=1;});
