// Browser contract tests for the compiled SPA. Synthetic identities and media only.
// No device discovery or live DNS: every browser request is intercepted.
const { chromium, webkit } = require("../../ui/node_modules/playwright");
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const root=path.resolve(__dirname,"../.."),out=path.join(root,".flint-build/ui-r11");
fs.mkdirSync(out,{recursive:true});
async function check(browser,width,before=false){
 const base=before?process.env.ROUTERKVM_BEFORE_STATIC:path.join(root,"static");if(!base)return;
 const ctx=await browser.newContext({viewport:{width,height:width<600?844:900},colorScheme:"light",reducedMotion:"reduce"});
 let page=await ctx.newPage();const requests=[],errors=[];
 page.setDefaultTimeout(7500);page.on("pageerror",e=>errors.push(String(e)));
 const manager="https://manager.invalid",dedicated="https://console.invalid";
 const slot="host-workbench",name="Studio PC",accessId="fixture-access-id",sess="fixture-session";
 let creds=[],role="owner";const ip="192.0.2.14";
 const target={slot,name,ip,mac:"02:12:34:56:78:90",monitorCount:2,fingerprint:"12:34:56:78"};
 const reg={version:1,revision:7,profiles:[{id:slot,name,monitors:[]}]};
 const json=(r,v,status=200)=>r.fulfill({status,json:v});
 await ctx.route("**/*",async r=>{
  const q=r.request(),u=new URL(q.url()),p=u.pathname,mgr=u.origin===manager;
  if(!mgr&&u.origin!==dedicated)return r.abort();
  if(q.resourceType()==="document")return r.fulfill({path:path.join(base,"index.html")});
  if(p.startsWith("/static/")){const f=path.join(base,p.substring(8));return fs.existsSync(f)?r.fulfill({path:f}):r.fulfill({status:404});}
  requests.push([mgr?"manager":"target",q.method(),p]);
  if(p==="/device/status")return json(r,{isSetup:true,surface:mgr?"manager":"console"});
  if(p==="/device")return json(r,{name:mgr?"Studio manager":name,authMode:"password"});
  if(p==="/flint/platform")return json(r,{platform:"openwrt",directoryMode:mgr,onboarding:false,name:mgr?"Studio manager":name,appVersion:"test-build",deviceId:"fixture-stable-id",capabilities:[],dedicatedTarget:mgr?"":slot,dedicatedMonitor:mgr?"":"primary",managerURL:manager,principal:{role:mgr?"owner":role,slot:mgr?"":slot,sessionId:sess}});
  if(mgr&&p==="/routerkvm/consoles")return json(r,[target]);
  if(!mgr&&p==="/routerkvm/integrations/presence"&&role==="owner"){
    assert.equal(u.searchParams.get("target"),slot);
    return json(r,{configured:false,state:"unknown"});
  }
  if(mgr&&p==="/routerkvm/sessions")return json(r,{sessions:[{sessionId:sess,role:"owner",host:"manager.invalid",slot:"",current:true}]});
  if(mgr&&p==="/routerkvm/target-access"){
   if(q.method()==="POST"){const body=q.postDataJSON();assert.equal(body.slot,slot);assert.equal(body.role,"view");assert.equal(body.action,"create");creds=[{name:body.name,slot,accessId,role:"view"}];return json(r,{accessId});}
   return json(r,{credentials:creds});
  }
  if(mgr&&p==="/flint/rpc"){const body=q.postDataJSON();return json(r,{jsonrpc:"2.0",id:body.id,result:body.method==="getLocalAuthSessionTimeout"?60:body.method==="getApiAccess"?{enabled:false,tokens:[]}:{enabled:false}});}
  if(p==="/routerkvm/targets")return json(r,reg);
  if(p==="/routerkvm/usb-inventory")return json(r,[]);
  if(p==="/routerkvm/network")return json(r,{slot,name,hostname:"studio-pc",mac:target.mac,currentIP:ip,mode:"dhcp",managementIP:"192.0.2.1",managementPort:9443,subnet:"192.0.2.0/24"});
  if(!mgr&&p==="/routerkvm/target-audit")return json(r,{events:[]});
  if(!mgr&&p==="/routerkvm/integrations/entities")return json(r,{target:slot,monitor:"primary",brokerReady:true,features:{camera:true}});
  return json(r,{error:"Not available in fixture"},403);
 });
 const button=n=>page.getByRole("button",{name:n,exact:true});
 const shot=async n=>{await page.waitForTimeout(300);assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),"horizontal overflow: "+n);await page.screenshot({path:path.join(out,(before?"before":"after")+"-"+width+"-"+n+".png")});};
 try{
  await page.goto(manager);await button("Manage "+name).waitFor();await shot("directory");if(before)return;
  await button("Manage "+name).click();await page.getByText("SHA-256",{exact:true}).waitFor();const form=page.locator('form[action="/routerkvm/open-console"]');
  assert.equal(await form.getAttribute("method"),"post");assert.equal(await form.getAttribute("target"),null);assert.equal(await form.locator('[name=slot]').inputValue(),slot);
  const manual=page.getByRole("link",{name:"Open directly in a new tab"});assert.equal(await manual.getAttribute("href"),"https://"+ip+"/");assert.equal(await manual.getAttribute("rel"),"noopener noreferrer");
  await page.getByRole("link",{name:"Manager settings"}).click();
  await page.locator('a[href="/manager/security"]:visible').first().click();await button("Grant access").click();
  await page.getByLabel("Access label").fill("Bench viewer");await page.getByLabel("Separate console password").fill("SyntheticPass123");await page.getByLabel("Current owner password").fill("SyntheticOwner123");
  await page.getByRole("dialog").getByRole("button",{name:/grant|create/i}).click();
  await page.getByText("Console access created",{exact:true}).waitFor();await button("Done").click();await page.getByText("Bench viewer",{exact:true}).waitFor();await shot("security");
  assert.ok(!requests.some(([s,,p])=>s==="manager"&&["/flint/open","/flint/video.ws","/flint/screenshot.jpg"].includes(p)));
  await page.goto(dedicated+"/settings/general");await page.getByText("KVM ID",{exact:true}).waitFor();await shot("console");
  assert.equal(await page.evaluate(()=>JSON.parse(sessionStorage.getItem("routerkvm-view-selection")).slot),slot);
  assert.equal(await page.getByRole("link",{name:"Open manager"}).getAttribute("href"),manager+"/manager");
  // The guest is a new tab, not an already running owner's timer or media pipeline.
  await page.close();page=await ctx.newPage();page.setDefaultTimeout(7500);page.on("pageerror",e=>errors.push(String(e)));
  role="view";const viewStart=requests.length;await page.goto(dedicated+"/settings/general");await page.getByText("Console viewer",{exact:true}).waitFor();assert.equal(await page.getByText("Name, hardware & network",{exact:true}).count(),0);
  await page.goto(dedicated+"/settings/mqtt");await page.getByText("Console viewer",{exact:true}).waitFor();assert.equal(await page.getByText("Manager settings",{exact:true}).count(),0);
  assert.deepEqual(requests.slice(viewStart).filter(([,,p])=>["/routerkvm/integrations/presence","/routerkvm/integrations/entities","/routerkvm/sessions","/routerkvm/target-access"].includes(p)),[]);
  assert.deepEqual(errors,[]);console.log("PASS",width,"manager directory, scoped handoff form, new grant, dedicated identity, viewer route boundary");
 }catch(e){console.error("Page:",page.url(),(await page.locator("body").innerText()).slice(0,600));throw e;}finally{await ctx.close();}
}
(async()=>{for(const [engine,size] of [[chromium,1280],[webkit,390]]){if(process.env.UI_ENGINE_ONLY&&engine.name()!==process.env.UI_ENGINE_ONLY)continue;const b=await engine.launch(engine===chromium?{headless:true,channel:"chrome"}:{executablePath:process.env.PW_WEBKIT_PATH});try{await check(b,size,true);await check(b,size);}finally{await b.close();}}})().catch(e=>{console.error(e);process.exitCode=1;});
