// Opt-in local-only browser protocol gate, launched by TestArchitectureThreeOrigins.
// Real TLS, CSP and browser-owned cookies. The CONNECT proxy only maps the
// three named origins to approved LOOPBACK NewTLSServer ports. No LAN I/O.
const http=require('node:http'),net=require('node:net');
const pw=require(process.env.ROUTERKVM_QA_PLAYWRIGHT||'playwright');
const mapping=JSON.parse(process.env.ROUTERKVM_QA_LOOPBACK_MAP);
if(Object.keys(mapping).length!==3||Object.values(mapping).some(x=>!/^127\.0\.0\.1:[0-9]+$/.test(x)))throw Error('offline test mapping invalid');
const manager='https://10.20.10.1:9443',primary='https://10.20.10.21';
const proxy=http.createServer((_,res)=>{res.writeHead(403);res.end()});
proxy.on('connect',(req,client,head)=>{
 const d=mapping[req.url];
 if(!d) return client.end('HTTP/1.1 403 Forbidden\r\n\r\n');
 const upstream=net.connect(+d.split(':')[1],'127.0.0.1',()=>{client.write('HTTP/1.1 200 Connection Established\r\n\r\n');if(head.length)upstream.write(head);upstream.pipe(client);client.pipe(upstream)});
 upstream.on('error',()=>client.destroy());client.on('error',()=>upstream.destroy());client.on('close',()=>upstream.destroy());
});
const timeout=30000; let phase='initializing'; const deadline=setTimeout(()=>{console.error('bounded browser deadline at '+phase);process.exit(2)},150000);deadline.unref();
(async()=>{
 await new Promise(r=>proxy.listen(0,'127.0.0.1',r));
 try {
 for(const engine of (process.env.ROUTERKVM_QA_ENGINES||'chromium,webkit').split(',')){
 phase=engine+' launch';const opts={headless:true,proxy:{server:'http://127.0.0.1:'+proxy.address().port}};
 if(engine==='chromium'&&process.env.ROUTERKVM_QA_CHROME)opts.executablePath=process.env.ROUTERKVM_QA_CHROME;
 const browser=await pw[engine].launch(opts);
 try{
 let ctx=await browser.newContext({ignoreHTTPSErrors:true,reducedMotion:'reduce',viewport:{width:engine==='webkit'?390:1280,height:900}}),page=await ctx.newPage(); let tab;
 ctx.setDefaultTimeout(timeout);
 const stages=[];ctx.on('response',async resp=>{const u=new URL(resp.url());if(u.pathname==='/routerkvm/open-console' && resp.status()===403){const h=await resp.request().allHeaders();console.error('handoff rejection',JSON.stringify({origin:h.origin,referer:h.referer,mode:h['sec-fetch-mode'],dest:h['sec-fetch-dest'],site:h['sec-fetch-site'],contentType:h['content-type'],hasCookie:!!h.cookie}),JSON.stringify((await resp.text()).slice(0,120)))}});page.on('pageerror',err=>console.error('UI error: '+err.message));ctx.on('response',resp=>{const u=new URL(resp.url());if(resp.status()>=400 && !u.pathname.startsWith('/static/'))console.error('HTTP '+resp.status()+' '+u.pathname)});ctx.on('response',resp=>{const p=new URL(resp.url());if(resp.request().isNavigationRequest())stages.push(p.origin+p.pathname+' '+resp.status())});
 await page.goto(manager+'/login-local');
 phase=engine+' login';let button;if(process.env.ROUTERKVM_QA_SPA){
 await page.locator('input[name=password]').fill('test-secret');
 await page.locator('input[name=password]').press('Enter');await page.waitForURL(u=>u.pathname==='/',{waitUntil:'domcontentloaded'});
 const activate=async el=>engine==='webkit'?el.press('Enter'):el.click();
 await activate(page.getByRole('button',{name:'Manage Office'}));
 button=page.getByRole('button',{name:'Open signed in to Office'});
 }else{
 const logged=await page.evaluate(async()=>{const r=await fetch('/auth/login-local',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({password:'test-secret'})});return r.status});
 if(logged!==200)throw Error('fixture login '+logged);
 phase=engine+' directory';await page.goto(manager+'/');
 // Use the real native navigation, no intercepted responses and no test
 // manipulation of Origin/Sec-Fetch/Referrer/CSP. Fixture HTML only.
 await page.evaluate(()=>{const f=document.createElement('form');f.method='POST';f.action='/routerkvm/open-console';const v=document.createElement('input');v.name='slot';v.value='default';f.append(v);const b=document.createElement('button');b.type='submit';b.id='qa-open';b.textContent='Open console';f.append(b);document.body.append(f)});
 button=page.locator('#qa-open');}
 phase=engine+' form';try {await button.waitFor({state:'visible'})}catch(err){console.error('Directory URL:'+new URL(page.url()).pathname+' Visible: '+(await page.locator('body').innerText()).slice(0,600));throw err}
 // Use the rendered current-tab form without overriding its native navigation.
 if(await button.evaluate(b=>b.form.target))throw Error('expected same-tab handoff');
 tab=page;page=await ctx.newPage();await page.goto(manager+'/',{waitUntil:'domcontentloaded'});
 await tab.bringToFront();if(engine==='webkit')await button.press('Enter');else await button.click();
 try{await tab.waitForURL(u=>u.origin===primary&&u.pathname==='/',{timeout})}catch{throw Error('handoff did not land on primary: '+stages.join(' | '))}
 const metadata=async p=>await p.evaluate(async()=>{const r=await fetch('/flint/platform');if(!r.ok)return {code:r.status};const m=await r.json();return {code:r.status,id:m.deviceId,slot:m.dedicatedTarget,manager:m.directoryMode}});
 phase=engine+' metadata';const a=await metadata(tab),mgr=await metadata(page);
 if(a.code!==200||a.slot!=='default'||mgr.code!==200||!mgr.manager||a.id===mgr.id)throw Error('bad endpoint session state '+JSON.stringify([a,mgr]));
 if(!stages.includes(primary+'/auth/accept-handoff 200'))throw Error('no real handoff receipt');
 if(process.env.ROUTERKVM_QA_SPA){
 phase=engine+' manager settings';const link=page.getByRole('link',{name:'Manager settings'});if(engine==='webkit')await link.press('Enter');else await link.click();await page.waitForURL(/\/manager/);
 phase=engine+' console settings';await tab.goto(primary+'/settings/general');await tab.getByText('KVM ID',{exact:true}).waitFor();await tab.getByText('Office',{exact:true}).first().waitFor();
 }
 console.log('PASS '+engine+' '+(process.env.ROUTERKVM_QA_SPA?'compiled SPA actual owner login, manager directory, two settings pages, ':'')+'native same-tab handoff and independent manager/console sessions.');
 await ctx.close();
 }finally{await browser.close()}
 }
 }finally{proxy.close()}
})().then(()=>process.exit(0),err=>{console.error(phase+': '+err.message);process.exit(1)});
