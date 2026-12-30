// Exercise a real top-level click from an unrelated origin (e.g. a chat link).
// The referring page exists ONLY in the test browser; no remote URL is fetched.
const { chromium }=require("../../ui/node_modules/playwright"),fs=require("fs"),path=require("path"),crypto=require("crypto");
const ca=fs.readFileSync(path.resolve(__dirname,"../../../Flint-access/router-viewer.crt"));
const pin=crypto.createHash("sha256").update(new crypto.X509Certificate(ca).publicKey.export({type:"spki",format:"der"})).digest("base64");
const target="https://10.20.10.1:9443/",ref="https://jetkvm-test.invalid/";
(async()=>{const b=await chromium.launch({executablePath:"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",args:["--ignore-certificate-errors-spki-list="+pin]});try{
const ctx=await b.newContext(),p=await ctx.newPage();await ctx.route(ref,r=>r.fulfill({contentType:"text/html",body:'<a href="'+target+'">Open local JetKVM</a>'}));
await p.goto(ref);let rootStatus=0;p.on("response",r=>{if(r.url()===target){rootStatus=r.status();console.log("Linked navigation:",rootStatus)}});await p.getByRole("link").click();if(rootStatus!==200)throw Error("Cross-site top-level link got "+rootStatus);await p.locator("input[name=password]").waitFor({timeout:15000});console.log("Link led to the upstream password form; not authenticated.");
}finally{await b.close()}})().then(()=>process.exit(0)).catch(e=>{console.error(e.message);process.exit(1)});

