# Upstream / RouterKVM source-surface comparison

Upstream: `d2d243fe2c07fdb148ef665ff4ed6e732a522f82`. Target: `9257d31291b7d4f62e62f1d2d856dc33ea812839`. Reproduce with `python3 ports/openwrt/compare-surfaces.py --target 9257d31291b7d4f62e62f1d2d856dc33ea812839`.

A declared browser method is not proof of a bearer RPC, MCP tool or working hardware. Empty parameters mean no declared named parameters, not unrestricted input. Exclusions below are the target's recorded classification at this revision and can be superseded by checklist work.

## Browser session RPC registry: 161 upstream names, 20 present in target manifest

|Method|Upstream handler|Bearer role upstream|Parameters|Input flag|Target declaration or exclusion|
|---|---|---|---|---|---|
|`absMouseReport`|`rpcAbsMouseReport`|Control|x, y, buttons|input|Target input, macros, HID and USB; deferred|
|`cancelStorageDownload`|`rpcCancelStorageDownload`|Control|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`checkUpdateComponents`|`rpcCheckUpdateComponents`|Admin|params, includePreRelease||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`checkUsbDevices`|`rpcCheckUsbDevices`|Admin|devices||Target input, macros, HID and USB; deferred|
|`createApiToken`|`rpcCreateAPIToken`|WebUI|name, role, client||declared: readonly_api|
|`deleteSerialCommandHistory`|`rpcDeleteSerialCommandHistory`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`deleteStorageFile`|`rpcDeleteStorageFile`|Admin|filename||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`deregisterDevice`|`rpcDeregisterDevice`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`emitTestLog`|`rpcEmitTestLog`|WebUI|level||declared: app_diagnostics|
|`factoryReset`|`rpcFactoryReset`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`generateWireguardKey`|`rpcGenerateWireguardKey`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`getATXState`|`rpcGetATXState`|View|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getActiveExtension`|`rpcGetActiveExtension`|View|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getApiAccess`|`rpcGetAPIAccess`|WebUI|||declared: readonly_api|
|`getAudioConfig`|`rpcGetAudioConfig`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getAutoUpdateState`|`rpcGetAutoUpdateState`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getBacklightSettings`|`rpcGetBacklightSettings`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getCameraState`|`rpcGetCameraState`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getCloudState`|`rpcGetCloudState`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`getDCPowerState`|`rpcGetDCPowerState`|View|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getDefaultLogLevel`|`rpcGetDefaultLogLevel`|Admin|||declared: app_diagnostics|
|`getDevChannelState`|`rpcGetDevChannelState`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getDevModeState`|`rpcGetDevModeState`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getDeviceCapabilities`|`rpcGetDeviceCapabilities`|View|||declared: local_console|
|`getDeviceID`|`rpcGetDeviceID`|View|||declared: local_console|
|`getDisplayRotation`|`rpcGetDisplayRotation`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getDisplaySchedule`|`rpcGetDisplaySchedule`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getEDID`|`rpcGetEDID`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getEDIDPresets`|`rpcGetEDIDPresets`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getExtraHostnames`|`rpcGetExtraHostnames`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getHostDisplayIdleMode`|`rpcGetHostDisplayIdleMode`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getJigglerConfig`|`rpcGetJigglerConfig`|Admin|||Target input, macros, HID and USB; deferred|
|`getJigglerState`|`rpcGetJigglerState`|View|||Target input, macros, HID and USB; deferred|
|`getKeyDownState`|`rpcGetKeysDownState`|View|||Target input, macros, HID and USB; deferred|
|`getKeyboardLayout`|`rpcGetKeyboardLayout`|View|||Target input, macros, HID and USB; deferred|
|`getKeyboardLayoutData`|`rpcGetKeyboardLayoutData`|View|||Target input, macros, HID and USB; deferred|
|`getKeyboardLayouts`|`keyboard`|View|||Target input, macros, HID and USB; deferred|
|`getKeyboardLedState`|`rpcGetKeyboardLedState`|View|||Target input, macros, HID and USB; deferred|
|`getKeyboardMacros`|`getKeyboardMacros`|Control|||Target input, macros, HID and USB; deferred|
|`getKeyboardTargetSystem`|`rpcGetKeyboardTargetSystem`|View|||Target input, macros, HID and USB; deferred|
|`getLocalAccess`|`rpcGetLocalAccess`|WebUI|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getLocalAuthSessionTimeout`|`rpcGetLocalAuthSessionTimeout`|Admin|||declared: local_console|
|`getLocalLoopbackOnly`|`rpcGetLocalLoopbackOnly`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getLocalVersion`|`rpcGetLocalVersion`|View|||declared: local_console|
|`getMicrophoneState`|`rpcGetMicrophoneState`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getMqttSettings`|`rpcGetMqttSettings`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`getMqttStatus`|`rpcGetMqttStatus`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`getNetbirdStatus`|`rpcGetNetbirdStatus`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`getNetworkSettings`|`rpcGetNetworkSettings`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getNetworkState`|`rpcGetNetworkState`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getOsServicesSettings`|`rpcGetOsServicesSettings`|Admin|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`getPublicIPAddresses`|`rpcGetPublicIPAddresses`|Admin|refresh||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getSSHKeyState`|`rpcGetSSHKeyState`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getSerialCommandHistory`|`rpcGetSerialCommandHistory`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getSerialSettings`|`rpcGetSerialSettings`|Admin|||Audio, camera, extension board, serial and power or physical display; excluded|
|`getStorageDownloadState`|`rpcGetStorageDownloadState`|View|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`getStorageSpace`|`rpcGetStorageSpace`|View|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`getStreamQualityFactor`|`rpcGetStreamQualityFactor`|Admin|||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`getSupportedVideoCodecs`|`rpcGetSupportedVideoCodecs`|Admin|||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`getTLSState`|`rpcGetTLSState`|Admin|||declared: app_identity|
|`getTailscaleStatus`|`rpcGetTailscaleStatus`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`getTimezones`|`rpcGetTimezones`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getUpdateStatus`|`rpcGetUpdateStatus`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`getUsbConfig`|`rpcGetUsbConfig`|Admin|||Target input, macros, HID and USB; deferred|
|`getUsbDevices`|`rpcGetUsbDevices`|Admin|||Target input, macros, HID and USB; deferred|
|`getUsbEmulationState`|`rpcGetUsbEmulationState`|View|||Target input, macros, HID and USB; deferred|
|`getUsbPointerType`|`rpcGetUsbPointerType`|Admin|||Target input, macros, HID and USB; deferred|
|`getVNCState`|`rpcGetVNCState`|Admin|||declared: view_only_vnc|
|`getVideoCodecPreference`|`rpcGetVideoCodecPreference`|Admin|||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`getVideoLogStatus`|`rpcGetVideoLogStatus`|Admin|||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`getVideoSleepMode`|`rpcGetVideoSleepMode`|Admin|||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`getVideoState`|`rpcGetVideoState`|View|||declared: capture_modes|
|`getVirtualMediaState`|`rpcGetVirtualMediaState`|View|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`getWakeOnLanDevices`|`rpcGetWakeOnLanDevices`|Control|||declared: wake_on_lan|
|`getWireguardSettings`|`rpcGetWireguardSettings`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`getWireguardStatus`|`rpcGetWireguardStatus`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`guestClipboardGet`|`rpcGuestClipboardGet`|Control|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`guestClipboardSet`|`rpcGuestClipboardSet`|Control|text||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`guestFileDrop`|`rpcGuestFileDrop`|Admin|drop||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`guestUpdateStart`|`rpcGuestUpdateStart`|Admin|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`keyboardReport`|`rpcKeyboardReport`|Control|modifier, keys|input|Target input, macros, HID and USB; deferred|
|`keypressReport`|`rpcKeypressReport`|Control|key, press|input|Target input, macros, HID and USB; deferred|
|`listStorageFiles`|`rpcListStorageFiles`|View|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`loginNetbird`|`rpcLoginNetbird`|Admin|setupKey||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`loginTailscale`|`rpcLoginTailscale`|Admin|authKey||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`logoutNetbird`|`rpcLogoutNetbird`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`logoutTailscale`|`rpcLogoutTailscale`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`mountBuiltinInstaller`|`rpcMountBuiltinInstaller`|Control|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`mountWithHTTP`|`rpcMountWithHTTP`|Control|url, mode||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`mountWithStorage`|`rpcMountWithStorage`|Control|filename, mode||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`parseWireguardConfig`|`rpcParseWireguardConfig`|Admin|text||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`reboot`|`rpcReboot`|Admin|force||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`relMouseReport`|`rpcRelMouseReport`|Control|dx, dy, buttons|input|Target input, macros, HID and USB; deferred|
|`renewDHCPLease`|`rpcRenewDHCPLease`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`retryTailscaleCertificate`|`rpcRetryTailscaleCertificate`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`revokeApiToken`|`rpcRevokeAPIToken`|WebUI|id||declared: readonly_api|
|`runKeyboardMacro`|`rpcRunKeyboardMacro`|Control|macro||Target input, macros, HID and USB; deferred|
|`sendCustomCommand`|`rpcSendCustomCommand`|Admin|command||Audio, camera, extension board, serial and power or physical display; excluded|
|`sendWOLMagicPacket`|`rpcSendWOLMagicPacket`|Control|macAddress||declared: wake_on_lan|
|`setATXPowerAction`|`rpcSetATXPowerAction`|Control|action||Audio, camera, extension board, serial and power or physical display; excluded|
|`setActiveExtension`|`rpcSetActiveExtension`|Admin|extensionId||Audio, camera, extension board, serial and power or physical display; excluded|
|`setApiAccessEnabled`|`rpcSetAPIAccessEnabled`|WebUI|enabled||declared: readonly_api|
|`setAudioConfig`|`rpcSetAudioConfig`|Admin|params||Audio, camera, extension board, serial and power or physical display; excluded|
|`setAutoUpdateState`|`rpcSetAutoUpdateState`|Admin|enabled||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setBacklightSettings`|`rpcSetBacklightSettings`|Admin|params||Audio, camera, extension board, serial and power or physical display; excluded|
|`setCloudUrl`|`rpcSetCloudUrl`|Admin|apiUrl, appUrl||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`setDCPowerState`|`rpcSetDCPowerState`|Control|enabled||Audio, camera, extension board, serial and power or physical display; excluded|
|`setDCRestoreState`|`rpcSetDCRestoreState`|Admin|state||Audio, camera, extension board, serial and power or physical display; excluded|
|`setDefaultLogLevel`|`rpcSetDefaultLogLevel`|Admin|level||declared: app_diagnostics|
|`setDevChannelState`|`rpcSetDevChannelState`|Admin|enabled||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setDevModeState`|`rpcSetDevModeState`|WebUI|enabled||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setDisplayRotation`|`rpcSetDisplayRotation`|Admin|params||Audio, camera, extension board, serial and power or physical display; excluded|
|`setDisplaySchedule`|`rpcSetDisplaySchedule`|Admin|params||Audio, camera, extension board, serial and power or physical display; excluded|
|`setEDID`|`rpcSetEDID`|Admin|edid||Audio, camera, extension board, serial and power or physical display; excluded|
|`setExtraHostnames`|`rpcSetExtraHostnames`|Admin|hostnames||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setHostDisplayIdleMode`|`rpcSetHostDisplayIdleMode`|Admin|enabled||Audio, camera, extension board, serial and power or physical display; excluded|
|`setJigglerConfig`|`rpcSetJigglerConfig`|Admin|jigglerConfig||Target input, macros, HID and USB; deferred|
|`setJigglerState`|`rpcSetJigglerState`|Control|enabled||Target input, macros, HID and USB; deferred|
|`setKeyboardLayout`|`rpcSetKeyboardLayout`|Admin|layout||Target input, macros, HID and USB; deferred|
|`setKeyboardMacros`|`setKeyboardMacros`|Admin|params||Target input, macros, HID and USB; deferred|
|`setKeyboardTargetSystem`|`rpcSetKeyboardTargetSystem`|Admin|system||Target input, macros, HID and USB; deferred|
|`setLocalAccess`|`rpcSetLocalAccess`|WebUI|enabled||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setLocalAuthSessionTimeout`|`rpcSetLocalAuthSessionTimeout`|Admin|timeoutMinutes||declared: local_console|
|`setLocalLoopbackOnly`|`rpcSetLocalLoopbackOnly`|Admin|enabled||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setMqttSettings`|`rpcSetMqttSettings`|Admin|settings||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`setNetbirdEnabled`|`rpcSetNetbirdEnabled`|Admin|enabled||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`setNetbirdManagementURL`|`rpcSetNetbirdManagementURL`|Admin|managementURL||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`setNetworkSettings`|`rpcSetNetworkSettings`|Admin|settings||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setOsServicesSettings`|`rpcSetOsServicesSettings`|Admin|settings||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`setPersonControl`|`rpcSetPersonControl`|WebUI|held||Target input, macros, HID and USB; deferred|
|`setSSHKeyState`|`rpcSetSSHKeyState`|WebUI|sshKey||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setSerialCommandHistory`|`rpcSetSerialCommandHistory`|Admin|commandHistory||Audio, camera, extension board, serial and power or physical display; excluded|
|`setSerialSettings`|`rpcSetSerialSettings`|Admin|settings||Audio, camera, extension board, serial and power or physical display; excluded|
|`setStreamQualityFactor`|`rpcSetStreamQualityFactor`|Admin|factor||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`setTLSState`|`rpcSetTLSState`|Admin|state||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`setTailscaleControlURL`|`rpcSetTailscaleControlURL`|Admin|controlURL||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`setTailscaleEnabled`|`rpcSetTailscaleEnabled`|Admin|enabled||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`setTailscaleExitNode`|`rpcSetTailscaleExitNode`|Admin|enabled||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`setTerminalPaused`|`rpcSetTerminalPaused`|Admin|terminalPaused||Audio, camera, extension board, serial and power or physical display; excluded|
|`setUsbConfig`|`rpcSetUsbConfig`|Admin|usbConfig||Target input, macros, HID and USB; deferred|
|`setUsbDevices`|`rpcSetUsbDevices`|Admin|devices||Target input, macros, HID and USB; deferred|
|`setUsbEmulationState`|`rpcSetUsbEmulationState`|Admin|enabled||Target input, macros, HID and USB; deferred|
|`setUsbPointerType`|`rpcSetUsbPointerType`|Admin|type||Target input, macros, HID and USB; deferred|
|`setVNCEnabled`|`rpcSetVNCEnabled`|Admin|enabled||declared: view_only_vnc|
|`setVNCPassword`|`rpcSetVNCPassword`|WebUI|password||declared: view_only_vnc|
|`setVideoCodecPreference`|`rpcSetVideoCodecPreference`|Admin|codec||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`setVideoSchedule`|`rpcSetVideoSchedule`|WebUI|periodUs, shiftUs||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`setVideoSleepMode`|`rpcSetVideoSleepMode`|Admin|duration||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`setVideoStreamPaused`|`rpcSetVideoStreamPaused`|WebUI|paused, hiddenTab||Rockchip encoder/diagnostic/stream lifecycle; direct native MJPEG with per-view leases rather than global rate controls|
|`setWakeOnLanDevices`|`rpcSetWakeOnLanDevices`|Admin|params||declared: wake_on_lan|
|`setWireguardSettings`|`rpcSetWireguardSettings`|Admin|settings||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`startCloudAdoption`|`rpcStartCloudAdoption`|WebUI|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`startStorageDownload`|`rpcStartStorageDownload`|Control|url, filename||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`startStorageFileUpload`|`rpcStartStorageFileUpload`|Admin|filename, size||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`switchTailscaleToBuiltin`|`rpcSwitchTailscaleToBuiltin`|Admin|||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`testMqttConnection`|`rpcTestMqttConnection`|Admin|settings||Cloud, VPN or external broker setup; excluded rather than modifying network or dialing out|
|`tryUpdate`|`rpcTryUpdate`|Admin|||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`tryUpdateComponents`|`rpcTryUpdateComponents`|Admin|params, includePreRelease, resetConfig||Router lifecycle, networking, credentials, clock, certificate provisioning or discovery; delegated to OpenWrt|
|`unmountImage`|`rpcUnmountImage`|Control|||Virtual media/file staging/guest agent; no install or writable target storage in this release|
|`wakeHost`|`rpcWakeHost`|Control||input|Target input, macros, HID and USB; deferred|
|`wheelReport`|`rpcWheelReport`|Control|wheelY, wheelX|input|Target input, macros, HID and USB; deferred|

## Upstream MCP tool contract

|Tool|Required upstream role|Upstream implementation|
|---|---|---|
|`screenshot`|View|`mcpTakeScreenshot`|
|`zoom`|View|`mcpZoom`|
|`click`|Control|`mcpClick`|
|`move_mouse`|Control|`mcpMove`|
|`drag`|Control|`mcpDrag`|
|`scroll`|Control|`mcpScroll`|
|`type_text`|Control|`mcpTypeText`|
|`paste_text`|Control|`mcpPasteText`|
|`copy_text`|Control|`mcpCopyText`|
|`press_key`|Control|`mcpPressKey`|
|`power`|Control|`mcpPower`|
|`mount_image`|Control|`mcpMountImage`|
|`unmount_image`|Control|`mcpUnmountImage`|
|`terminal`|Control|`mcpTerminal`|
|`serial`|Control|`mcpSerial`|
|`list_methods`|Admin|`mcpListMethods`|
|`call_method`|Admin|`mcpCallMethod`|
|`shell`|Admin|`mcpShell`|

Inspect actual authenticated `tools/list` for each port role and target; names alone cannot attest argument schema, side effects, result ordering or real-device delivery.

## Upstream primary HTTP registrations (web.go)

Paths in nested groups below are relative to that group, and constants are shown by Go identifier.

|Group|Verb|Path expression|Upstream source line|
|---|---|---|---|
|`r`|GET|`"/robots.txt"`|174|
|`r`|POST|`"/auth/login-local"`|185|
|`r`|GET|`"/device/status"`|188|
|`r`|POST|`"/device/setup"`|191|
|`r`|GET|`"/metrics"`|196|
|`r`|POST|`"/api/rpc"`|198|
|`r`|GET|`"/api/screenshot"`|199|
|`r`|POST|`"/api/mcp"`|200|
|`developerModeRouter`|GET|`"/pprof/"`|207|
|`developerModeRouter`|GET|`"/pprof/cmdline"`|208|
|`developerModeRouter`|GET|`"/pprof/profile"`|209|
|`developerModeRouter`|POST|`"/pprof/symbol"`|210|
|`developerModeRouter`|GET|`"/pprof/symbol"`|211|
|`developerModeRouter`|GET|`"/pprof/trace"`|212|
|`developerModeRouter`|GET|`"/pprof/allocs"`|213|
|`developerModeRouter`|GET|`"/pprof/block"`|214|
|`developerModeRouter`|GET|`"/pprof/goroutine"`|215|
|`developerModeRouter`|GET|`"/pprof/heap"`|216|
|`developerModeRouter`|GET|`"/pprof/mutex"`|217|
|`developerModeRouter`|GET|`"/pprof/threadcreate"`|218|
|`protected`|GET|`localSignalingPath`|227|
|`protected`|GET|`"/webrtc/stats"`|228|
|`protected`|GET|`cameraSocketPath`|229|
|`protected`|POST|`"/cloud/register"`|230|
|`protected`|GET|`"/cloud/state"`|231|
|`protected`|GET|`"/device"`|232|
|`protected`|POST|`"/auth/logout"`|233|
|`protected`|POST|`"/auth/password-local"`|235|
|`protected`|PUT|`"/auth/password-local"`|236|
|`protected`|DELETE|`"/auth/local-password"`|237|
|`protected`|POST|`"/storage/upload"`|238|
|`protected`|POST|`"/device/send-wol/:mac-addr"`|240|
|`protected`|GET|`"/diagnostics"`|242|

## Target UI file changes since upstream

A copied or unchanged UI component may still be disabled by capability or missing transport.

```text
M	ui/src/components/ActionBar.tsx
M	ui/src/components/AgentAccessSection.tsx
M	ui/src/components/AgentAccessSettings.tsx
M	ui/src/components/FlowPage.tsx
M	ui/src/components/Header.tsx
M	ui/src/components/InfoBar.tsx
M	ui/src/components/OcrOverlay.tsx
M	ui/src/components/WebRTCVideo.tsx
M	ui/src/components/popovers/WakeOnLan/Index.tsx
M	ui/src/components/sidebar/connectionStats.tsx
M	ui/src/hooks/stores.ts
M	ui/src/hooks/useJsonRpc.ts
M	ui/src/hooks/useVncState.ts
M	ui/src/main.tsx
A	ui/src/routerkvm/Brand.tsx
A	ui/src/routerkvm/Diagnostics.tsx
A	ui/src/routerkvm/DisplayName.tsx
A	ui/src/routerkvm/MjpegSurface.tsx
A	ui/src/routerkvm/RouterKVMCaptureModes.tsx
A	ui/src/routerkvm/Updates.tsx
A	ui/src/routerkvm/capabilities.ts
A	ui/src/routerkvm/ocr-frame.ts
A	ui/src/routerkvm/profile.json
A	ui/src/routerkvm/routerkvm.svg
A	ui/src/routerkvm/transport.ts
M	ui/src/routes/devices.$id.settings.access._index.tsx
M	ui/src/routes/devices.$id.settings.access.local-auth.tsx
M	ui/src/routes/devices.$id.settings.access.vnc.tsx
M	ui/src/routes/devices.$id.settings.appearance.tsx
M	ui/src/routes/devices.$id.settings.developer.tsx
M	ui/src/routes/devices.$id.settings.general._index.tsx
M	ui/src/routes/devices.$id.settings.tsx
M	ui/src/routes/devices.$id.settings.video.tsx
M	ui/src/routes/devices.$id.tsx
M	ui/src/routes/login-local.tsx
M	ui/src/webrtc/signaling/index.ts
```
