#!/usr/bin/env python3
"""Compare the port's declared surface with the pinned stock RPC inventory.

This is a diff-inventory gate, not a feature-parity score. Passing this check does
not prove a button works. Behavioral gates exercise handlers and original UI.
"""
import json, pathlib, re, subprocess, sys
root=pathlib.Path(__file__).resolve().parents[2]
upstream=(root/"ports/openwrt/UPSTREAM").read_text().strip()
stock=subprocess.check_output(["git","-C",str(root),"show",upstream+":jsonrpc.go"],text=True)
table=stock.split("var rpcHandlers = map[string]RPCHandler{",1)[1].split("\n}",1)[0]
methods=set(re.findall(r'^\s*"([^"]+)"\s*:',table,re.M))
fs=json.loads((root/"ui/src/routerkvm/profile.json").read_text())["features"]
supported={m for f in fs for m in f["methods"]}
# Exclude by explicit family, never silently assume a new upstream method is
# platform-specific. Names added upstream must be assigned/reviewed individually.
excluded={
"Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt":
"""reboot getNetworkState getNetworkSettings setNetworkSettings renewDHCPLease getTimezones getAutoUpdateState setAutoUpdateState getDevChannelState setDevChannelState getUpdateStatus checkUpdateComponents tryUpdate tryUpdateComponents getDevModeState setDevModeState getSSHKeyState setSSHKeyState setTLSState retryTailscaleCertificate factoryReset getLocalLoopbackOnly setLocalLoopbackOnly getLocalAccess setLocalAccess getExtraHostnames setExtraHostnames getPublicIPAddresses""",
"Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out":
"""deregisterDevice getCloudState setCloudUrl startCloudAdoption getTailscaleStatus setTailscaleEnabled setTailscaleExitNode loginTailscale logoutTailscale switchTailscaleToBuiltin setTailscaleControlURL getNetbirdStatus setNetbirdEnabled loginNetbird logoutNetbird setNetbirdManagementURL getMqttSettings setMqttSettings getMqttStatus testMqttConnection getWireguardSettings setWireguardSettings generateWireguardKey getWireguardStatus parseWireguardConfig""",
"Target input, macros, HID and USB; deferred":
"""getKeyboardLedState getKeyDownState keyboardReport keypressReport absMouseReport relMouseReport wheelReport wakeHost setJigglerState getJigglerState setJigglerConfig getJigglerConfig getUsbEmulationState setUsbEmulationState getUsbConfig setUsbConfig getUsbDevices setUsbDevices getUsbPointerType setUsbPointerType checkUsbDevices getKeyboardLayout setKeyboardLayout getKeyboardLayouts getKeyboardLayoutData getKeyboardTargetSystem setKeyboardTargetSystem getKeyboardMacros setKeyboardMacros runKeyboardMacro setPersonControl""",
"Virtual media/file staging/guest agent; no install or writable target storage in this release":
"""getOsServicesSettings setOsServicesSettings setVideoSchedule guestClipboardGet guestClipboardSet guestFileDrop guestUpdateStart mountBuiltinInstaller unmountImage getVirtualMediaState getStorageSpace mountWithHTTP mountWithStorage listStorageFiles deleteStorageFile startStorageFileUpload startStorageDownload getStorageDownloadState cancelStorageDownload""",
"Audio, camera, extension board, serial and power or physical display; excluded":
"""getEDID setEDID getEDIDPresets getHostDisplayIdleMode setHostDisplayIdleMode setDisplayRotation getDisplayRotation setBacklightSettings getBacklightSettings setDisplaySchedule getDisplaySchedule setAudioConfig getAudioConfig getDCPowerState setDCPowerState setDCRestoreState getActiveExtension setActiveExtension getATXState setATXPowerAction getSerialSettings setSerialSettings sendCustomCommand getSerialCommandHistory setSerialCommandHistory deleteSerialCommandHistory setTerminalPaused getCameraState getMicrophoneState""",
"Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls":
"""getStreamQualityFactor setStreamQualityFactor getSupportedVideoCodecs getVideoCodecPreference setVideoCodecPreference getVideoLogStatus getVideoSleepMode setVideoSleepMode setVideoStreamPaused""",
"App diagnostics provided instead of full appliance log facilities":
"""getDefaultLogLevel setDefaultLogLevel emitTestLog""",
}
reason={m:why for why,names in excluded.items() for m in names.split() if m not in supported}
unknown=methods-(set(reason)|supported)
stale=(set(reason)|supported)-methods
if unknown or stale:
 sys.exit(f"Review method inventory: unclassified={sorted(unknown)} absent-upstream={sorted(stale)}")
if len(supported)!=sum(len(f["methods"]) for f in fs): sys.exit("duplicate capability method")
if len({f["id"] for f in fs})!=len(fs): sys.exit("duplicate capability")
print(f"{len(methods)} distinct upstream session RPCs: {len(supported)} implemented or runtime-gated, {len(reason)} explicitly out of profile. Not a feature percentage.")
for f in fs:
 print(f"{f['id']}: {', '.join(f['methods']) or '(non-RPC capability)'}")
for why in excluded:
 print(f"{sum(1 for v in reason.values() if v==why):2} {why}")
