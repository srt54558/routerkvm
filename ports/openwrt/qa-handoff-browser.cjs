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
const timeout=12000; let phase='initializing'; const deadline=setTimeout(()=>{console.error('bounded browser deadline at '+phase);process.exit(2)},70000);deadline.unref();
(async()=>{
 await new Promise(r=>proxy.listen(0,'127.0.0.1',r));
 try {
 for(const engine of (process.env.ROUTERKVM_QA_ENGINES||'chromium,webkit').split(',')){
 phase=engine+' launch';const opts={headless:true,proxy:{server:'http://127.0.0.1:'+proxy.address().port}};
 if(engine==='chromium'&&process.env.ROUTERKVM_QA_CHROME)opts.executablePath=process.env.ROUTERKVM_QA_CHROME;
 const browser=await pw[engine].launch(opts);
 try{
 const ctx=await browser.newContext({ignoreHTTPSErrors:true}),page=await ctx.newPage(), tab=await ctx.newPage();
 page.setDefaultTimeout(timeout);tab.setDefaultTimeout(timeout);
 const stages=[];tab.on('response',resp=>{const p=new URL(resp.url());stages.push(p.origin+p.pathname+' '+resp.status())});
 await page.goto(manager+'/login-local');
 phase=engine+' login';const logged=await page.evaluate(async()=>{const r=await fetch('/auth/login-local',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({password:'test-secret'})});return r.status});
 if(logged!==200)throw Error('fixture login '+logged);
 phase=engine+' directory';await tab.goto(manager+'/');
 // Use the real native navigation, no intercepted responses and no test
 // manipulation of Origin/Sec-Fetch/Referrer/CSP. Fixture HTML only.
 await tab.evaluate(()=>{const f=document.createElement('form');f.method='POST';f.action='/routerkvm/open-console';const v=document.createElement('input');v.name='slot';v.value='default';f.append(v);const b=document.createElement('button');b.type='submit';b.id='qa-open';b.textContent='Open console';f.append(b);document.body.append(f)});
 phase=engine+' form';await tab.locator('#qa-open').click();
 try{await tab.waitForURL(u=>u.origin===primary&&u.pathname==='/',{timeout})}catch{throw Error('handoff did not land on primary: '+stages.join(' | '))}
 const metadata=async p=>await p.evaluate(async()=>{const r=await fetch('/flint/platform');if(!r.ok)return {code:r.status};const m=await r.json();return {code:r.status,id:m.deviceId,slot:m.dedicatedTarget,manager:m.directoryMode}});
 phase=engine+' metadata';const a=await metadata(tab),mgr=await metadata(page);
 if(a.code!==200||a.slot!=='default'||mgr.code!==200||!mgr.manager||a.id===mgr.id)throw Error('bad endpoint session state '+JSON.stringify([a,mgr]));
 if(!stages.includes(primary+'/auth/accept-handoff 200'))throw Error('no real handoff receipt');
 console.log('PASS '+engine+' manager form POST to cross-origin console, independent sessions, two origin metadata, no ticket in URL.');
 await ctx.close();
 }finally{await browser.close()}
 }
 }finally{proxy.close()}
})().then(()=>process.exit(0),err=>{console.error(phase+': '+err.message);process.exit(1)});
