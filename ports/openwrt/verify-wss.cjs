// Opt-in loopback-only browser verification: synthetic source; never connects to a router.
const {chromium,webkit}=require("../../ui/node_modules/playwright");
const fs=require("node:fs"),crypto=require("node:crypto"),assert=require("node:assert/strict");
(async()=>{
 const base=new URL(process.env.ROUTERKVM_TEST_URL);if(base.hostname!=="127.0.0.1"||base.protocol!=="https:")throw Error("loopback fixture only");
 const cert=new crypto.X509Certificate(fs.readFileSync(process.env.ROUTERKVM_TEST_CERT)),pin=crypto.createHash("sha256").update(cert.publicKey.export({type:"spki",format:"der"})).digest("base64");
 const wk=process.env.TEST_WEBKIT==="1", browser=wk?await webkit.launch({executablePath:process.env.PW_WEBKIT_PATH}):await chromium.launch({executablePath:"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",args:["--ignore-certificate-errors-spki-list="+pin]});
 try {
  const page=await browser.newPage({ignoreHTTPSErrors:wk,viewport:wk?{width:390,height:844}:{width:1400,height:840}}),errors=[],urls=[];
  page.on("pageerror",e=>errors.push(e.message));page.on("websocket",ws=>urls.push(new URL(ws.url()).pathname));
  await page.goto(base.href);await page.locator("input[name=password]").fill("local-fixture-password");await page.getByRole("button",{name:/^log in$/i}).click();
  await page.waitForFunction(()=>document.querySelector("canvas[data-painted=true]")?.width===640);
  const channel=await page.locator("canvas[data-painted=true]").evaluate(el=>el.getContext("2d").getImageData(4,4,1,1).data[0]);
  await page.waitForFunction(c=>{const el=document.querySelector("canvas[data-painted=true]");return el?.getContext("2d").getImageData(4,4,1,1).data[0]!==c},channel);
  assert(urls.includes("/flint/video.ws"));assert.equal(await page.locator('img[data-testid=flint-hdmi]').count(),0);
  assert.equal(await page.getByRole("button",{name:"Listen to HDMI audio"}).count(),0);
  const tool = page.getByTestId("action-bar-host-media");
  if (!(await tool.isVisible())) {
    const more = page.getByRole("button",{name:/more actions|more/i}).first();
    await more.click();
    await page.getByRole("menuitem",{name:/audio.*camera/i}).click();
  } else await tool.click();
  const mute = page.getByRole("switch",{name:"HDMI audio"});
  await mute.waitFor();
  await page.getByTestId("host-media-speaker-status").getByText("Playing").waitFor();
  assert(urls.includes("/flint/audio.ws"));
  await mute.uncheck();
  await page.getByTestId("host-media-speaker-status").getByText("Muted").waitFor();
  await page.keyboard.press("Escape");
  await page.getByRole("button",{name:"Pause video"}).click();await page.waitForFunction(async()=> (await (await fetch("/flint/status")).json()).viewers===0);
  assert.deepEqual(errors,[]);console.log((wk?"WebKit":"Chrome")+" PASS: authenticated WSS changing Canvas pixels, PCM play/mute, pause/idle. Synthetic HDMI only.");await page.close();
 }finally{await browser.close()}
})().then(()=>process.exit(0),e=>{console.error(e);process.exit(1)});
