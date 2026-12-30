// Isolated Mac-only UI qualification. No SSH, no router credentials or network.
// Synthetic color bars stand in for UGREEN HDMI. Never include in the deployable archive.
const fs=require("node:fs"),path=require("node:path"),https=require("node:https"),os=require("node:os"),cp=require("node:child_process");
const repo=path.resolve(__dirname,"../.."),root=path.join(repo,"static"),tmp=fs.mkdtempSync(path.join(os.tmpdir(),"jetkvm-fixture-"));
let server;const known=new Set(),active=new Map();let frames=0,bytes=0,minutes=30;
try{
 const jpg=cp.execFileSync("ffmpeg",["-hide_banner","-loglevel","error","-f","lavfi","-i","smptebars=size=640x360","-frames:v","1","-vcodec","mjpeg","-f","image2pipe","pipe:1"]);
 const json=(r,code,v)=>{r.writeHead(code,{"Content-Type":"application/json","Cache-Control":"no-store"});r.end(JSON.stringify(v));};
 const type={".html":"text/html",".js":"application/javascript",".css":"text/css",".svg":"image/svg+xml",".woff2":"font/woff2",".png":"image/png",".webp":"image/webp",".ico":"image/x-icon",".webmanifest":"application/manifest+json"};
 server=require("node:http").createServer(async(q,r)=>{
   const u=new URL(q.url,"https://127.0.0.1"),p=u.pathname,auth=q.headers.cookie?.includes("fixture=active");
   if(p==="/device/status")return json(r,200,{isSetup:true,sku:"jetkvm"});
   if(q.method==="POST"&&p==="/auth/login-local"){let b="";for await(const s of q)b+=s;if(JSON.parse(b).password!=="local-fixture-password")return json(r,401,{});r.setHeader("Set-Cookie","fixture=active; HttpOnly; SameSite=Strict; Path=/");return json(r,200,{ok:true});}
   if(q.method==="POST"&&p==="/auth/logout"){r.setHeader("Set-Cookie","fixture=; Max-Age=0; Path=/");return json(r,200,{ok:true});}
   if(p==="/device"||p.startsWith("/flint/")){if(!auth)return json(r,401,{code:"session_expired"});
    if(p==="/flint/rpc"){let s="";for await(const b of q)s+=b;const msg=JSON.parse(s);if(msg.method==="setLocalAuthSessionTimeout")minutes=msg.params.timeoutMinutes;return json(r,200,{jsonrpc:"2.0",id:msg.id,result:minutes});}
    if(p==="/device")return json(r,200,{authMode:"password",deviceId:"offline-fixture"});
    if(p==="/flint/platform")return json(r,200,{name:"Offline fixture",appVersion:"test-build",systemVersion:"test-os",capabilities:[]});
    if(p==="/flint/status")return json(r,200,{state:active.size?"streaming":"idle",viewers:active.size,frames,bytes,age_ms:active.size?10:-1});
    if(p==="/flint/open"){const id=require("crypto").randomUUID();known.add(id);return json(r,200,{id});}
    if(p==="/flint/stop"){let s="";for await(const b of q)s+=b;const {id}=JSON.parse(s);active.get(id)?.();return json(r,200,{});}
    if(p==="/flint/video.mjpeg"){const id=u.searchParams.get("id");if(!known.delete(id))return json(r,410,{});r.writeHead(200,{"Content-Type":"multipart/x-mixed-replace; boundary=bar","Cache-Control":"no-store"});
      const t=setInterval(()=>{r.write("--bar\r\nContent-Type: image/jpeg\r\nContent-Length: "+jpg.length+"\r\n\r\n");r.write(jpg);r.write("\r\n");frames++;bytes+=jpg.length},70);
      const done=()=>{clearInterval(t);active.delete(id);r.destroy()};active.set(id,done);r.on("close",()=>{clearInterval(t);active.delete(id)});return;}
    return json(r,404,{});
   }
   const rel=p.startsWith("/static/")?p.slice(8):["/","/login-local","/settings","/settings/general","/settings/video","/settings/appearance","/settings/access"].includes(p)?"index.html":null;
   if(!rel||rel.includes("..")||!fs.existsSync(path.join(root,rel)))return json(r,404,{});
   r.writeHead(200,{"Content-Type":type[path.extname(rel)]||"application/octet-stream"});fs.createReadStream(path.join(root,rel)).pipe(r);
 });
 server.listen(0,"127.0.0.1",()=>{const port=server.address().port; const proc=cp.spawn(process.execPath,[path.join(__dirname,"verify-console.cjs")],{stdio:"inherit",env:{...process.env,CANDIDATE_UI:"0",FLINT_TEST_URL:"http://127.0.0.1:"+port}});
 proc.on("exit",(code)=>{server.closeAllConnections();server.close();fs.rmSync(tmp,{recursive:true,force:true});process.exit(code??1)});});
}catch(e){console.error(e.message);if(server)server.close();fs.rmSync(tmp,{recursive:true,force:true});process.exit(1)}
