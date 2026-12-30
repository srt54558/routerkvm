// Run against the unmodified d2d243f Vite lab at loopback; never use production.
// Compares the actual, unchanged upstream toolbar/footer structures, not pictures
// from someone's target. The optional screenshot masks the synthetic video stage.
const {chromium}=require("../../ui/node_modules/playwright"),path=require("path");
(async()=>{const b=await chromium.launch({executablePath:"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"});try{
 const ctx=await b.newContext({viewport:{width:1536,height:864}});
 await ctx.route("**/*",r=>{if(new URL(r.request().url()).hostname!=="127.0.0.1")return r.abort();return r.continue()});
 await ctx.addInitScript(()=>{window.name="lab:dark:default";});const p=await ctx.newPage();p.on("pageerror",e=>console.error(e.message));
 await p.goto("http://127.0.0.1:46579/",{waitUntil:"domcontentloaded"});await p.getByRole("button",{name:"Settings",exact:true}).filter({visible:true}).waitFor({timeout:40000});
 const boxes=await p.getByRole("button").evaluateAll(es=>es.filter(e=>e.getBoundingClientRect().width>0&&!e.closest('[inert]')).map(e=>{const r=e.getBoundingClientRect();return [e.getAttribute("aria-label")||e.innerText,Math.round(r.x),Math.round(r.y),Math.round(r.width),Math.round(r.height)]}));
 console.log("Unmodified upstream lab controls",JSON.stringify(boxes));await p.screenshot({path:path.resolve(__dirname,"../../.flint-build/reference-console.png"),mask:[p.locator("video")],maskColor:"#26313c"});await ctx.close();
}finally{await b.close()}})().then(()=>process.exit(0)).catch(e=>{console.error(e.message);process.exit(1)});
