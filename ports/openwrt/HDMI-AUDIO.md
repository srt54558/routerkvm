# HDMI audio on OpenWrt

This is **audio from the HDMI source**, not a microphone on the viewer or a virtual USB speaker on the target. For a qualified card the router copies stereo signed 16-bit PCM at 48 kHz; no FFmpeg, encoder, ALSA install or audio recording is needed. The capture broker checks the paired device identity and descriptor before passing the FD to an unprivileged helper. One capture consumer per physical audio interface is currently supported. The upstream toolbar's media popover shows the reason if another viewer already owns it.

Playback follows the selected *visible* video session. The first painted video frame, browser autoplay policy, mute/volume preferences and current login all matter. Going idle or leaving the page releases the lease. The browser decodes sample values and schedules Web Audio buffers; no separate connection button is required. If the browser blocks autoplay, normal interaction with the console unlocks it. A stream of valid all-zero PCM is distinct from a device that supplies no PCM packets.

## Observed hardware boundary

On a stock Flint 4, UGREEN 25854 (1de1:f105), config 1, USB audio streaming interface 3, alternate 1 advertises one adaptive isochronous IN endpoint 0x83, 192-byte packets, bInterval=4; the Type I/UAC1 descriptors specify one format (stereo, 16-bit little-endian, 48000 samples/s). Linux's [usbfs ABI](https://github.com/torvalds/linux/blob/v6.12/include/uapi/linux/usbdevice_fs.h) defines the interface and URB operations used in this profile.

A bounded diagnostic against the existing r5 broker on 2026-12-31, without recording audio or forcing a video stream, saw the interface change to alternate 1. Three samples showed the native helper waiting in USBDEVFS_REAPURB after interface claim, format negotiation and initial transfer submission. No complete 20-ms chunk arrived during the bounded observation and the interface returned to alternate 0 on disconnect. The HDMI source was not configured to play a known test sound. This does **not** establish that the source was muted, the card is defective, or simultaneous HDMI video and audio cannot work. Hardware-advertised audio support is not proof of audible playback.

The helper protocol distinguishes busy/unsupported/disconnected, failure to claim/set alt/choose sample rate/submit or reap, repeated empty/error packets and first-chunk timeout. A transport is not reported as playing until a properly sized PCM chunk arrives. The implementation never detaches a kernel driver or resets the dongle.

## Acceptance

- Host-only C fixture in capture/ugreen25854/tests/pcm.c checks the readiness byte, claim/alt/frequency/submission errors, empty transfers, repeated packet errors, and complete silent samples.
- The Go WSS fixture checks the original PCM bytes, scope and revocation as well as readable failure reasons.
- Browser gate verifies automatic playback, original media action, mute and idle teardown with synthetic PCM; this is **not** actual sound qualification.
- For a physical check: the owner selects the HDMI audio output on the target, plays a known short sound, opens the selected live video and unmutes via the original audio toolbar. Confirm audible output, mute/release, reconnection and lip-sync on the actual device. Do not copy private audio or reset the router, target or capture card. If the source produces no usable frames, report the actual stage rather than fabricating a tone or claiming success.
