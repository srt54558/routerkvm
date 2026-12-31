// Local TLS fixture ONLY. The USB inventory response is simulated; authentication,
// target registry, save/reload handlers and original React UI are real.
const {chromium}=require("../../ui/node_modules/playwright");
const fs=require("fs"),crypto=require("crypto"),assert=require("node:assert/strict");
const origin=new URL(process.env.ROUTERKVM_TEST_URL||"");if(origin.hostname!=="127.0.0.1"||origin.protocol!=="https:")throw Error("loopback fixture required");
const leaf=new crypto.X509Certificate(fs.readFileSync(process.env.ROUTERKVM_TEST_CERT));const pin=crypto.createHash("sha256").update(leaf.publicKey.export({type:"spki",format:"der"})).digest("base64");
(async()=>{const browser=await chromium.launch({executablePath:"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",args:["--ignore-certificate-errors-spki-list="+pin]});
try{const p=await browser.newPage();await p.route("**/*",route=>{const u=new URL(route.request().url());if(u.origin!==origin.origin)return route.abort();
 if(u.pathname==="/routerkvm/usb-inventory")return route.fulfill({json:[{kind:"capture",path:"1-1.1",interface:"1.1",controller:"0".repeat(32),vidpid:"1de1:f105"},{kind:"capture",path:"1-1.2",interface:"1.1",controller:"0".repeat(32),vidpid:"1de1:f105"}]});return route.continue()});
await p.goto(origin.href);await p.locator("input[name=password]").fill("local-fixture-password");await p.getByRole("button",{name:/^log in$/i}).click();await p.waitForURL(u=>u.pathname==="/");await p.goto(origin.origin+"/settings/general");
await p.getByText("Targets and monitors",{exact:true}).click();await p.getByRole("button",{name:"Pause this tab for pairing"}).click();await p.waitForFunction(()=>fetch("/flint/status").then(r=>r.json()).then(j=>j.viewers===0));
await p.locator("label").filter({hasText:"Add monitor"}).locator("select").selectOption({index:1});await p.locator("label").filter({hasText:"Add monitor"}).locator("select").selectOption({index:2});
await p.getByRole("button",{name:"Save profiles"}).click();await p.getByText("Targets saved",{exact:true}).waitFor();let reg=await p.evaluate(()=>fetch("/routerkvm/targets").then(r=>r.json()));assert.equal(reg.profiles[0].monitors.length,2);
await p.getByRole("button",{name:"Use these ports temporarily for another computer"}).click();await p.getByRole("button",{name:"Save profiles"}).click();await p.waitForFunction(()=>fetch("/routerkvm/targets").then(r=>r.json()).then(s=>s.profiles.some(x=>x.replaces==="default")));
assert.equal(await p.evaluate(()=>fetch("/flint/status?slot=default&monitor=primary").then(r=>r.status)),409);
await p.getByRole("button",{name:"Remove target"}).click();await p.getByRole("button",{name:"Save profiles"}).click();await p.waitForFunction(()=>fetch("/routerkvm/targets").then(r=>r.json()).then(s=>s.profiles.length===1));console.log("PASS real browser: paired identical HDMI devices as two monitors, parked default target, refused parked view, restored original.");
}finally{await browser.close()}})().catch(e=>{console.error(e);process.exit(1)});
