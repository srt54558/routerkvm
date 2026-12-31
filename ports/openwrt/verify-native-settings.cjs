// Opt-in: use only the real app listening on the generated loopback TLS fixture.
const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const { chromium, webkit } = require("../../ui/node_modules/playwright");

async function main() {
  const base = new URL(process.env.ROUTERKVM_TEST_URL);
  assert.equal(base.hostname, "127.0.0.1");
  assert.equal(base.protocol, "https:");
  const cert = new crypto.X509Certificate(fs.readFileSync(process.env.ROUTERKVM_TEST_CERT));
  const pin = crypto.createHash("sha256").update(cert.publicKey.export({ type: "spki", format: "der" })).digest("base64");
  const mobile = process.env.TEST_WEBKIT === "1";
  const browser = mobile ? await webkit.launch({executablePath:process.env.PW_WEBKIT_PATH}) : await chromium.launch({
    executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    args: ["--ignore-certificate-errors-spki-list=" + pin]
  });
  const dir = path.join(__dirname, "../../.flint-build/ux-proof");
  fs.mkdirSync(dir, {recursive:true});
  try {
    const page = await browser.newPage({ignoreHTTPSErrors:mobile, viewport:mobile?{width:390,height:844}:{width:1400,height:840}});
    const errors = [];
    page.on("pageerror", e=>errors.push(String(e)));
    await page.goto(base.href);
    await page.locator("input[name=password]").fill("local-fixture-password");
    await page.getByRole("button",{name:/^log in$/i}).click();
    await page.waitForFunction(()=>document.querySelector("canvas[data-painted=true]")?.width===640);
    await page.goto(new URL("/settings/developer",base).href);
    const exportButton=page.getByRole("button",{name:"Export JSON"});
    await exportButton.waitFor();
    await page.screenshot({path:path.join(dir,(mobile?"phone":"desktop")+"-diagnostics.png")});
    const expand=page.getByRole("button",{name:"Show details"});
    await expand.click();
    await page.getByText("Frames published",{exact:true}).waitFor();
    const [download]=await Promise.all([page.waitForEvent("download"),exportButton.click()]);
    assert.match(download.suggestedFilename(),/^routerkvm-diagnostics-.*\.json$/);
    const payload=JSON.parse(fs.readFileSync(await download.path(),"utf8"));
    assert.equal(payload.schema,1);
    assert.ok(Array.isArray(payload.http.events));
    await page.getByRole("button",{name:"Hide details"}).click();
    assert.equal(await page.getByText("Frames published",{exact:true}).count(),0);
    await page.evaluate(()=>fetch("/auth/logout-local",{method:"POST"}));
    assert.deepEqual(errors,[]);
    console.log("PASS",mobile?"phone WebKit":"desktop Chrome","real local app diagnostics, disclosure, scoped export.");
  } finally {await browser.close();}
}
main().catch(e=>{console.error(e);process.exitCode=1;});
