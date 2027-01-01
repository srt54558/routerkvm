#!/usr/bin/env python3
"""Emit a read-only, reproducible SOURCE inventory, not a feature parity score.

Both arguments are committed Git object names in this checkout. We never
execute source from either commit. Read user-visible acceptance evidence in
checklist.md; roles here are upstream metadata and NOT an access policy.
"""
import argparse
import ast
import json
import pathlib
import re
import subprocess

ROOT = pathlib.Path(__file__).resolve().parents[2]


def git(*args):
    return subprocess.check_output(["git", "-C", str(ROOT), *args], text=True)


def resolved(revision):
    return git("rev-parse", "--verify", "--end-of-options", revision+"^{commit}").strip()


def blob(rev, path):
    return git("show", rev+":"+path)


def reasons(rev):
    tree = ast.parse(blob(rev, "ports/openwrt/check-capabilities.py"))
    for stmt in tree.body:
        if isinstance(stmt, ast.Assign) and isinstance(stmt.targets[0], ast.Name) and stmt.targets[0].id == "excluded":
            return {name: why for why, names in ast.literal_eval(stmt.value).items() for name in names.split()}
    raise ValueError("RPC exclusions not found; audit the registry shape")


# Surface ownership is not authorization. In particular, an installation policy
# referenced from a console is not an installation credential. Fail on new
# declared RPCs until ownership is reviewed instead of defaulting to "target".
def ownership(name, feature, exclusion):
    declared = {
        "installation": "getLocalAuthSessionTimeout setLocalAuthSessionTimeout getApiAccess setApiAccessEnabled createApiToken revokeApiToken getDefaultLogLevel setDefaultLogLevel emitTestLog getVNCState setVNCEnabled setVNCPassword",
        "target identity": "getDeviceID getDeviceCapabilities getTLSState",
        "target (manager-owned legacy WoL list; prefer bound target wake)": "getWakeOnLanDevices setWakeOnLanDevices sendWOLMagicPacket",
        "target (shared installed binary)": "getLocalVersion",
        "target": "getKeyboardMacros setKeyboardMacros",
        "monitor": "getVideoState",
    }
    if feature:
        hits = [scope for scope, names in declared.items() if name in names.split()]
        if len(hits) != 1:
            raise ValueError("Classify declared method ownership: "+name)
        return hits[0]
    if exclusion.startswith(("Router lifecycle", "Cloud, VPN")):
        return "policy-excluded stock method"
    if exclusion.startswith(("Audio, camera", "Rockchip", "Virtual media")):
        return "unsupported appliance method"
    if exclusion.startswith("Target input"):
        return "stock method not exposed; inspect bound target input alternatives"
    if exclusion.startswith("App diagnostics"):
        return "stock appliance diagnostics not exposed"
    raise ValueError("Classify upstream method or exclusion: "+name)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", default="HEAD")
    args = parser.parse_args()
    target = resolved(args.target)
    up = resolved(blob(target, "ports/openwrt/UPSTREAM").strip())
    reg = json.loads(blob(target, "ui/src/routerkvm/profile.json"))
    features = {method: f["id"] for f in reg["features"] for method in f["methods"]}
    excluded = reasons(target)
    master = blob(up, "jsonrpc.go")
    table = master.split("var rpcHandlers = map[string]RPCHandler{", 1)[1].split("\n}", 1)[0]
    rows = []
    for line in table.splitlines():
        m = re.match(r'^\s*"([^"]+)"\s*:\s*\{Func:\s*(\w+)', line)
        if not m:
            if re.match(r'^\s*"[^"]+"\s*:', line):
                raise ValueError("Unrecognised RPC row: "+line)
            continue
        name, handler = m.groups()
        role = re.search(r'Role:\s*APIRole(\w+)', line)
        params = re.search(r'Params:\s*\[\]string\{([^}]*)\}', line)
        rows.append((name, handler, (role[1] if role else "Admin"), ", ".join(re.findall(r'"([^"]+)"', params[1])) if params else "", "input" if re.search(r'Input:\s*true', line) else "", features.get(name, ""), excluded.get(name, "")))
    if not rows or len(set(r[0] for r in rows)) != len(rows):
        raise ValueError("Unexpected empty or duplicate RPC registry")
    print("# Upstream / RouterKVM source-surface comparison\n")
    print(f"Upstream: `{up}`. Target: `{target}`. Reproduce with `python3 ports/openwrt/compare-surfaces.py --target {target}`.\n")
    print("A declared browser method is not proof of a bearer RPC, MCP tool or working hardware. Empty parameters mean no declared named parameters, not unrestricted input. Exclusions below are the target's recorded classification at this revision and can be superseded by checklist work.\n")
    print(f"## Browser session RPC registry: {len(rows)} upstream names, {sum(bool(r[5]) for r in rows)} present in target manifest\n")
    print("Ownership below describes the port's scope, not availability by every bearer or browser role. Browser-only features (OCR, zoom/minimap, display preferences and codec choice) are not JSON-RPC methods. Dedicated clients may inspect only their trusted target and chosen monitor; state-changing installation controls belong on the manager.\n")
    print("|Method|Upstream handler|Bearer role upstream|Parameters|Input flag|Ownership / boundary|Target declaration or exclusion|\n|---|---|---|---|---|---|---|")
    for n,h,r,p,i,f,why in sorted(rows):
        print(f"|`{n}`|`{h}`|{r}|{p}|{i}|{ownership(n,f,why)}|{('declared: '+f) if f else (why or 'UNCLASSIFIED: review')}|")
    print("\n## Upstream MCP tool contract\n\n|Tool|Required upstream role|Upstream implementation|\n|---|---|---|")
    for n,role,handler in re.findall(r'Name:\s*"([^"]+)",\s*Role:\s*APIRole(\w+),[^\n]*?Run:\s*(\w+)',blob(up,"api_mcp.go")):
        print(f"|`{n}`|{role}|`{handler}`|")
    print("\nInspect actual authenticated `tools/list` for each port role and target; names alone cannot attest argument schema, side effects, result ordering or real-device delivery.\n")
    print("## Upstream primary HTTP registrations (web.go)\n\nPaths in nested groups below are relative to that group, and constants are shown by Go identifier.\n\n|Group|Verb|Path expression|Upstream source line|\n|---|---|---|---|")
    for lineno,line in enumerate(blob(up,"web.go").splitlines(),1):
        m=re.match(r'\s*(\w+)\.(GET|POST|DELETE|PUT|PATCH|HEAD)\(("[^"]*"|\w+)\s*,',line)
        if m: print(f"|`{m[1]}`|{m[2]}|`{m[3]}`|{lineno}|")
    print("\n## Target UI file changes since upstream\n\nA copied or unchanged UI component may still be disabled by capability or missing transport.\n\n```text")
    print(git("diff","--name-status",up,target,"--","ui/src").rstrip())
    print("```")


if __name__ == "__main__":
    main()
