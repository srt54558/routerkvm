import { useEffect } from "react";
import { useLocation } from "react-router";

import { useAudioPrefs, usePlaybackStatus } from "./AudioPreferences";
import { currentTarget } from "./target-selection";
import { useRouterKVMTransport } from "./transport";

const sampleRate = 48_000;
const framesPerChunk = 960;
const channels = 2;
const chunkBytes = framesPerChunk * channels * 2;

function setStatus(label: string, error = false) {
  usePlaybackStatus.setState({ label, error });
}

// Headless renderer. The original toolbar owns mute, not the capture element.
// Do not claim hardware merely because a browser is waiting for user activation.
export default function HdmiAudio() {
  const pictureReady = useRouterKVMTransport(s => s.localFrame);
  const enabled = useAudioPrefs(s => s.enabled && s.gain > 0);
  useLocation();
  const { slot, monitor } = currentTarget();
  useEffect(() => {
    if (!enabled) {
      setStatus("Muted");
      return;
    }
    if (!pictureReady) {
      setStatus("Waiting for video");
      return;
    }
    let ctx: AudioContext;
    try {
      ctx = new AudioContext();
    } catch {
      setStatus("Audio playback is not supported in this browser", true);
      return;
    }
    const gain = ctx.createGain();
    gain.gain.value = useAudioPrefs.getState().gain;
    gain.connect(ctx.destination);
    const query = new URLSearchParams({ slot, monitor });
    const options = { method: "POST", cache: "no-store" as const };
    let closed = false,
      started = false,
      lease = "",
      next = 0,
      silentChunks = 0,
      attempt = 0;
    let ws: WebSocket | undefined;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const stop = (id: string) => {
      if (!id) return;
      void fetch("/flint/stop?" + query, {
        ...options,
        keepalive: true,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id }),
      }).catch(() => {});
    };
    const connect = async () => {
      if (closed || ctx.state !== "running" || started) return;
      started = true;
      setStatus("Waiting for HDMI audio");
      try {
        const response = await fetch("/flint/open?" + query, options);
        if (!response.ok)
          throw new Error(
            response.status === 401
              ? "Sign in again to hear audio"
              : "Cannot open an audio session",
          );
        const { id } = await response.json();
        if (closed) {
          stop(id);
          return;
        }
        lease = id;
        const params = new URLSearchParams(query);
        params.set("id", id);
        ws = new WebSocket("wss://" + location.host + "/flint/audio.ws?" + params);
        ws.binaryType = "arraybuffer";
        ws.onclose = e => {
          if (closed) return;
          stop(lease);
          lease = "";
          started = false;
          setStatus(e.reason || "HDMI audio connection closed", true);
          if ([1006, 1011, 1013].includes(e.code) && attempt < 3)
            retry = setTimeout(
              () => {
                void connect();
              },
              1000 * 2 ** attempt++,
            );
        };
        ws.onmessage = ({ data }) => {
          if (
            closed ||
            ctx.state !== "running" ||
            !(data instanceof ArrayBuffer) ||
            data.byteLength !== chunkBytes
          )
            return;
          const now = ctx.currentTime;
          const prefs = useAudioPrefs.getState();
          const offset = prefs.delay / 1000;
          if (next - now > 0.12 + offset) return; // bound playout latency for slow clients
          gain.gain.setTargetAtTime(prefs.gain, now, 0.01);
          const buffer = ctx.createBuffer(channels, framesPerChunk, sampleRate);
          const samples = new DataView(data);
          let hasSignal = false;
          for (let c = 0; c < channels; c++) {
            const dest = buffer.getChannelData(c);
            for (let i = 0; i < framesPerChunk; i++) {
              dest[i] = samples.getInt16((i * channels + c) * 2, true) / 32768;
              hasSignal ||= dest[i] !== 0;
            }
          }
          const source = ctx.createBufferSource();
          source.buffer = buffer;
          source.connect(gain);
          next = Math.max(next, now + 0.015 + offset);
          source.start(next);
          next += buffer.duration;
          silentChunks = hasSignal ? 0 : silentChunks + 1;
          const label = silentChunks > 50 ? "Receiving digital silence" : "Playing";
          if (usePlaybackStatus.getState().label !== label) setStatus(label);
          attempt = 0;
        };
      } catch (e) {
        if (!closed) setStatus(e instanceof Error ? e.message : "Audio unavailable", true);
      }
    };
    const interact = () => {
      if (ctx.state === "suspended")
        void ctx
          .resume()
          .then(connect)
          .catch(() => {});
    };
    ctx.onstatechange = () => {
      if (!closed && ctx.state === "running") void connect();
    };
    if (ctx.state === "running") void connect();
    else {
      setStatus("Tap or click the console to hear sound");
      document.addEventListener("pointerup", interact, true);
      document.addEventListener("keydown", interact, true);
      // Browsers permitting autoplay can start even without another gesture.
      void ctx
        .resume()
        .then(connect)
        .catch(() => {});
    }
    return () => {
      closed = true;
      clearTimeout(retry);
      document.removeEventListener("pointerup", interact, true);
      document.removeEventListener("keydown", interact, true);
      ctx.onstatechange = null;
      ws?.close();
      stop(lease);
      gain.disconnect();
      void ctx.close().catch(() => {});
      setStatus("Paused");
    };
  }, [enabled, pictureReady, slot, monitor]);
  return null;
}
