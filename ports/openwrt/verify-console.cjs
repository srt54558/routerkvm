// Real deployed API, cert pinned through SSH. CANDIDATE_UI=1 replaces ONLY static
// response bytes inside this ephemeral browser, enabling qualification pre-deploy.
// A real upstream login replaces the previous device login: use --live ONLY
// in a user-approved maintenance window, before handing over the new service.
// Offline mode changes no real app state. Optional screenshots mask all video.
const {chromium,webkit}=require("../../ui/node_modules/playwright"),fs=require("fs"),path=require("path"),crypto=require("crypto"),tls=require("tls");
const repo=path.resolve(__dirname,"../.."),base=path.dirname(repo),addr=process.env.ROUTERKVM_TEST_URL||process.env.ROUTERKVM_URL,origin=new URL(addr);
const offline=!!process.env.ROUTERKVM_TEST_URL; if(offline&&origin.hostname!=="127.0.0.1")throw Error("Fixture must be loopback"); if(!offline&&!process.argv.includes("--live"))throw Error("Use offline fixture or explicitly request --live");
const pem=offline?(process.env.ROUTERKVM_TEST_CERT?fs.readFileSync(process.env.ROUTERKVM_TEST_CERT):null):fs.readFileSync(process.env.ROUTERKVM_CERT);
const cert=pem?new crypto.X509Certificate(pem):null,pin=cert?crypto.createHash("sha256").update(cert.publicKey.export({type:"spki",format:"der"})).digest("base64"):null;
const pwd=offline?"local-fixture-password":fs.readFileSync(process.env.ROUTERKVM_PASSWORD_FILE,"utf8").trim();const sleep=ms=>new Promise(r=>setTimeout(r,ms));
(async()=>{
 const wk=process.env.TEST_WEBKIT==="1", mobile=wk||process.env.MOBILE==="1", override=process.env.CANDIDATE_UI==="1";
 // Before starting the disposable non-interactive WebKit context, verify the
 // exact target leaf against the SSH-fetched certificate; never alter system trust.
 if(pem) await new Promise((ok,fail)=>{const s=tls.connect({host:origin.hostname,port:origin.port,ca:pem},()=>{const f=s.getPeerCertificate().fingerprint256;s.end();f===cert.fingerprint256?ok():fail(Error("TLS pin mismatch"))});s.once("error",fail);});
 const b=wk?await webkit.launch({executablePath:path.join(repo,".flint-build/webkit-test/pw_run.sh"),headless:true}):await chromium.launch({executablePath:"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",args:pin?["--ignore-certificate-errors-spki-list="+pin]:[]});
 try{
 const ctx=await b.newContext({viewport:mobile?{width:390,height:844}:{width:1536,height:864},ignoreHTTPSErrors:!!pem&&wk,isMobile:mobile,hasTouch:mobile}),p=await ctx.newPage();p.setDefaultTimeout(16000);
 console.log("Test browser connected to "+(offline?"offline fixture":"real router"));
 const errors=[],unexpected=[],originSet=new Set(), calls=new Set();
 p.on("pageerror",e=>{errors.push(e.message);console.error("Page error:",e.message)});p.on("websocket",ws=>{const u=new URL(ws.url());if(u.host!==origin.host||u.protocol!=="wss:"||u.pathname!=="/flint/video.ws")unexpected.push("unexpected WebSocket "+u.pathname)});
 await ctx.route("**/*",async route=>{const u=new URL(route.request().url());if(u.origin!==addr){unexpected.push("unexpected origin "+u.origin);return route.abort()};originSet.add(u.origin);
 if(offline && u.pathname==="/routerkvm/updates"){
   if (route.request().postDataJSON().action!=="check") throw Error("Unexpected upgrade");
   return route.fulfill({json:{version:"9.0.0-r1",available:true}});
 }
 if(override){const rel=u.pathname.startsWith("/static/")?u.pathname.slice(8):["/","/login-local","/settings","/settings/general","/settings/video","/settings/appearance","/settings/access"].includes(u.pathname)?"index.html":null;
 if(rel!==null && !rel.includes("..")&&fs.existsSync(path.join(repo,"static",rel))){return route.fulfill({path:path.join(repo,"static",rel)});}}
 if(!u.pathname.startsWith("/static/"))calls.add(u.pathname);
 return route.continue();});
 await p.goto(addr+"/",{waitUntil:"domcontentloaded"});await p.locator("input[name=password]").fill(pwd);console.log("login form ready");await p.getByRole("button",{name:/^log in$/i}).click();
 const img=p.locator('[data-testid="flint-hdmi"]');await img.waitFor({state:"attached"});console.log("media element attached");
 await p.waitForFunction(()=>{const e=document.querySelector('[data-testid="flint-hdmi"]');return e?.tagName==="CANVAS"&&e.dataset.painted==="true"},{},{timeout:25000});
 const dims=await img.evaluate(el=>[el.width,el.height]);console.log("Authenticated upstream device route:",wk?"WebKit":"Chrome",mobile?"phone viewport":"desktop",dims);
 const buttons=()=>p.getByRole("button").evaluateAll(es=>es.filter(e=>e.getBoundingClientRect().width>0&& !e.closest('[inert]')).map(e=>[e.getAttribute("aria-label")||e.innerText,e.disabled]));
 console.log("Upstream toolbar+status actions",await buttons());
 const boxes=await p.getByRole("button").evaluateAll(es=>es.filter(e=>e.getBoundingClientRect().width>0&&!e.closest('[inert]')).map(e=>{const r=e.getBoundingClientRect();return [e.getAttribute("aria-label")||e.innerText, Math.round(r.x),Math.round(r.y),Math.round(r.width),Math.round(r.height)]}));console.log("Upstream layout coordinates",JSON.stringify(boxes)); const settings=p.getByRole("button",{name:"Settings",exact:true});if(!await settings.isEnabled())throw Error("Settings inaccessible");
 if(!mobile){const media=p.getByRole("button",{name:"Virtual media",exact:true});if(await media.count()!==0)throw Error("Expected explicit USB media unavailability");}
 const pause=p.getByRole("button",{name:"Pause video",exact:true});
 await pause.click();await img.waitFor({state:"detached"});
 await p.getByRole("button",{name:"Resume video",exact:true}).click();
 await img.waitFor({state:"attached"});
 await p.getByRole("button",{name:"Connection",exact:true}).click();await p.getByText("Connection stats",{exact:true}).first().waitFor();await p.getByText("WSS / Canvas · LAN",{exact:true}).waitFor();console.log("Upstream connection sidebar/sheet reflects actual capture transport");
 const closeStats=p.getByRole("button",{name:/^close/i}).last();if(await closeStats.isVisible())await closeStats.click();else await p.getByRole("button",{name:"Connection",exact:true}).click();
 await settings.click();if(mobile){await p.getByRole("link",{name:/RouterKVM/}).first().click();}
 await p.getByText("OpenWrt native build",{exact:false}).first().waitFor();
 await p.getByText("Check for updates",{exact:true}).waitFor();
 if(offline){
   await p.getByText("Check for updates",{exact:true}).click();
   const install=p.getByText("Install update",{exact:true});
   await install.waitFor();
   await install.click();
   await p.getByRole("dialog").getByRole("button",{name:"Cancel"}).click();
 }
 if(await p.getByText(/Factory reset|Reboot device|Automatic updates|Virtual keyboard|Keyboard and mouse/i).count())throw Error("Unavailable controls still visible");
 if(!mobile){
   await p.getByRole("link",{name:"Diagnostics",exact:true}).click();
   await p.getByRole("button",{name:"Export JSON"}).waitFor();
   await p.getByRole("link",{name:"Agents and API",exact:true}).click();
   await p.getByText("Allow read-only screenshots",{exact:false}).waitFor();
 }
 if(mobile){await p.getByRole("link",{name:"Settings",exact:true}).click();}
 await p.getByRole("link",{name:"Video",exact:true}).first().click();await p.getByTestId("video-scaling-select").waitFor();
 console.log("Original Video settings:",await p.getByTestId("video-scaling-select").innerText(),await p.getByText("Native JPEG frames",{exact:false}).count());
 if(mobile){await p.getByRole("link",{name:"Settings",exact:true}).click();}
 await p.getByRole("link",{name:"Password and HTTPS",exact:true}).first().click();await p.getByTestId("local-session-timeout").waitFor();await p.waitForFunction(()=>!document.querySelector('[data-testid="local-session-timeout"]')?.disabled);console.log("Original Access settings control",await p.getByTestId("local-session-timeout").innerText());
 if(mobile){await p.getByRole("link",{name:"Settings",exact:true}).click();}
 await p.getByRole("link",{name:"Appearance",exact:true}).first().click();await p.getByRole("radiogroup",{name:"Theme",exact:true}).waitFor();
 const dark=p.getByRole("radio",{name:"Dark",exact:true});if(await dark.isVisible()){await dark.click();await p.waitForFunction(()=>document.documentElement.classList.contains("dark"));}
 await p.getByRole("link",{name:"Close",exact:true}).filter({visible:true}).last().click();await img.waitFor({state:"attached"});
 if(!mobile){await p.getByRole("button",{name:"Full screen",exact:true}).click();await p.waitForFunction(()=>!!document.fullscreenElement);await p.evaluate(()=>document.exitFullscreen());}
 if(process.env.MASKED_SHOT==="1")await p.screenshot({path:path.join(repo,".flint-build/console-"+(mobile?"mobile":"desktop")+".png"),mask:[img],maskColor:"#26313c"});
 const s=await p.evaluate(()=>fetch("/flint/status").then(r=>r.json()));console.log("Live status",s);
 await p.getByRole("button",{name:"Account",exact:true}).click();await p.getByText("Log out",{exact:true}).last().click();await p.locator("input[name=password]").waitFor();
 if(await p.evaluate(()=>fetch("/flint/status").then(r=>r.status))!==401)throw Error("logout not enforced");
 if(errors.length||unexpected.length)throw Error(JSON.stringify({errors,unexpected}));console.log("Full upstream console controls, views and logout verified. Router API calls:",[...calls].join(", "));
 await ctx.close();
 }finally{await b.close()}
})().then(()=>process.exit(0)).catch(e=>{console.error(e.message);process.exit(1)});

