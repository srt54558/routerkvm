import { useEffect, useState } from "react";
import api from "@/api";
import { Button } from "@components/Button";
import { InputFieldWithLabel } from "@components/InputField";
import { SettingsSection } from "@components/SettingsSection";
import notifications from "@/notifications";

// Metadata only. Changing a console label never changes router hostname,
// DNS, listener binding, allowed origins, mDNS or certificate SANs.
export function RouterKVMDisplayName() {
  const [name, setName] = useState("");
  const [saved, setSaved] = useState("");
  const [ready, setReady] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error,setError] = useState<string|null>(null);
  useEffect(() => {
    const controller = new AbortController();
    void api.GET("/flint/platform", {signal:controller.signal}).then(async r=>{
      if(!r.ok) throw new Error();
      const p=await r.json(); if(typeof p.name!=="string") throw new Error();
      if(!controller.signal.aborted){ setName(p.name);setSaved(p.name);setReady(true); }
    }).catch(()=>{if(!controller.signal.aborted)setError("Couldn't load the installation name.")});
    return ()=>controller.abort();
  }, []);
  const save = async () => {
    setBusy(true);setError(null);
    try {
      const r=await api.PUT("/flint/display-name",{name});
      const p=await r.json(); if(!r.ok || typeof p.name !== "string") throw new Error(typeof p.error==="string"?p.error:"Couldn't save the installation name.");
      setSaved(p.name);setName(p.name);
      window.dispatchEvent(new CustomEvent("flint-display-name",{detail:p.name}));
      notifications.success("Installation name saved");
    } catch (e) {setError(e instanceof Error?e.message:"Couldn't save the installation name.");}
    finally {setBusy(false);}
  };
  return <SettingsSection><form className="space-y-3" onSubmit={(e)=>{e.preventDefault();void save();}}>
    <InputFieldWithLabel label="Installation name" description="Shown in the manager. Renaming this installation does not rename a KVM or change its address." value={name} onChange={(e)=>setName(e.target.value)} disabled={!ready||busy} error={error}/>
    <Button size="SM" theme="light" type="submit" text="Save name" loading={busy} disabled={!ready||busy||name===saved||!name.trim()}/>
  </form></SettingsSection>;
}
