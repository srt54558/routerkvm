// Run off-router with Node supporting native type stripping.
import assert from "node:assert/strict";
import {currentTarget,clearTargetSelection,targetURL,targetNavigation} from "../../ui/src/routerkvm/target-selection.ts";
const map=new Map();
globalThis.sessionStorage={getItem:k=>map.get(k)??null,setItem:(k,v)=>map.set(k,v),removeItem:k=>map.delete(k)};
function at(p){globalThis.location=new URL(p,"https://router.invalid");}
for(const storage of [true,false]){
 clearTargetSelection();if(!storage){globalThis.sessionStorage={getItem:()=>{throw Error("unavailable")},setItem:()=>{throw Error("unavailable")},removeItem:()=>{throw Error("unavailable")}}}
 at("/?slot=lab&monitor=second");assert.deepEqual(currentTarget(),{slot:"lab",monitor:"second"});assert.equal(targetNavigation("/settings"),"/settings?slot=lab&monitor=second");
 at("/settings/general");assert.equal(targetURL("/flint/open"),"/flint/open?slot=lab&monitor=second");at("/");assert.equal(currentTarget().slot,"lab");
 at("/?slot=lab&slot=other&monitor=second");assert.equal(currentTarget().slot,"");at("/?monitor=second");assert.equal(currentTarget().slot,"");at("/login-local");clearTargetSelection();assert.deepEqual(currentTarget(),{slot:"default",monitor:"primary"});
}
console.log("PASS slot and monitor preserved across settings, cross-tab state not global; missing/duplicate kept invalid; login clears stale pairing.");
