// Mac/offline only. Actual signed-in profile and local Tesseract worker, synthetic HDMI.
const fs=require('node:fs'),crypto=require('node:crypto'),assert=require('node:assert/strict');
const pw=require('../../ui/node_modules/playwright');
(async()=>{
 const base=new URL(process.env.ROUTERKVM_TEST_URL);
 if(base.hostname!=='127.0.0.1'||base.protocol!=='https:')throw Error('Requires loopback TLS fixture');
 const cert=new crypto.X509Certificate(fs.readFileSync(process.env.ROUTERKVM_TEST_CERT));
 const pin=crypto.createHash('sha256').update(cert.publicKey.export({type:'spki',format:'der'})).digest('base64');
 const wk=process.env.TEST_WEBKIT==='1';
 const browser=wk?await pw.webkit.launch(process.env.PW_WEBKIT_PATH?{executablePath:process.env.PW_WEBKIT_PATH}:{}):await pw.chromium.launch({executablePath:process.env.PW_CHROME_PATH||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',args:['--ignore-certificate-errors-spki-list='+pin]});
 try{
 const context=await browser.newContext({viewport:{width:1500,height:800},ignoreHTTPSErrors:wk,serviceWorkers:'block'}), page=await context.newPage();
 const seen=new Set(), external=[], errors=[];
 page.on('pageerror',e=>{errors.push(e.message);console.error(e.message)});
 page.on('console',m=>{if(m.type()==='error')console.error('browser:',m.text().slice(0,250))});
 await context.route('**/*',async r=>{
  const u=new URL(r.request().url());if(u.origin!==base.origin){external.push(u.origin);return r.abort();}
  seen.add(u.pathname);
  return r.continue();
 });
 await page.goto(base.href,{waitUntil:'domcontentloaded'});await page.locator('input[name=password]').fill('local-fixture-password');
 await page.getByRole('button',{name:/^log in$/i}).click();
 const img=page.getByTestId('flint-hdmi'),copy=page.getByRole('button',{name:'Copy text',exact:true});
 await img.waitFor({state:'attached'});await page.waitForFunction(()=>document.querySelector('[data-testid=flint-hdmi]')?.naturalWidth===960);
 // viewport changes exercise object-contain/pillarbox and letterbox with CSS-native mapping.
 const download=page.waitForEvent("download");
 await page.getByRole("button",{name:"Screenshot",exact:true}).click();
 const saved=await download;
 assert.deepEqual(fs.readFileSync(await saved.path()),fs.readFileSync(require("node:path").join(__dirname,"service/testdata/ocr-selection.jpg")));
 console.log("Screenshot matches original JPEG byte-for-byte");
 const results=[];
 for(const dims of [{width:1500,height:640},{width:1260,height:1000}]){
  await page.setViewportSize(dims);
  console.log("Testing OCR",dims);await copy.click();await page.getByText('Drag to select text region.',{exact:false}).waitFor();
  const b=await img.boundingBox();const s=Math.min(b.width/960,b.height/540);
  const x=b.x+(b.width-960*s)/2,y=b.y+(b.height-540*s)/2;
  await page.mouse.move(x+55*s,y+190*s);await page.mouse.down();await page.mouse.move(x+610*s,y+285*s,{steps:10});await page.mouse.up();
  const result=page.getByRole('dialog').locator('textarea');await result.waitFor({timeout:40000});
  const val=(await result.inputValue()).trim();assert.equal(val,'JETKVM BIOS 42');
  results.push(dims.width+'x'+dims.height+': '+val);
  await page.getByRole('dialog').getByRole('button',{name:/cancel/i}).click();
  await page.getByRole('dialog').waitFor({state:'hidden'});
  await page.waitForFunction(()=>!document.querySelector('[style*="cursor: crosshair"], [style*="cursor: default"] .bg-black\\/20'));
 }
 await page.getByRole('button',{name:'Account',exact:true}).click();
 await page.getByText('Log out',{exact:true}).last().click();await page.locator('input[name=password]').waitFor();
 assert.equal(external.length,0); assert.deepEqual(errors,[]);
 console.log('Original OCR control decoded selected source pixels only:',results.join('; '),'No endpoint other than fixture; tools did not send any wake packet.');
 }finally{await browser.close()}
})().then(()=>process.exit(0)).catch(e=>{console.error(e);process.exit(1)});
