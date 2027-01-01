import { useCallback, useEffect, useRef, useState } from "react";

import { useRTCStore, type VncState } from "@hooks/stores";
import { type JsonRpcRequest, useJsonRpc } from "@hooks/useJsonRpc";

export function useVncState(enabled = true) {
  const channel = useRTCStore(store => store.rpcDataChannel);
  const [state, setState] = useState<VncState | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const revision = useRef(0);

  const onEvent = useCallback((payload: JsonRpcRequest) => {
    if (payload.method !== "vncState") return;
    revision.current++;
    setUnavailable(false);
    setState(payload.params as VncState);
  }, []);
  const { send } = useJsonRpc(onEvent);

  const refresh = useCallback(() => {
    if (!enabled) return;
    const request = ++revision.current;
    void send("getVNCState", {}, resp => {
      if (revision.current !== request) return;
      if ("error" in resp) {
        if (resp.error.code === -32601) {
          setUnavailable(true);
          setState(null);
        }
        return;
      }
      setUnavailable(false);
      setState(resp.result as VncState);
    });
  }, [send, enabled]);

  const apply = useCallback((next: VncState) => {
    revision.current++;
    setState(next);
  }, []);

  useEffect(() => {
    // Settings stays mounted across disconnects. Wait for a snapshot from this channel.
    setState(null);
    setUnavailable(false);
  }, [channel]);

  useEffect(refresh, [refresh]);
  // This portable transport has no RTC state-event channel. Refresh only
  // while the actual settings page is mounted.
  useEffect(() => {
    if (!enabled || import.meta.env.VITE_ROUTERKVM_VIEW_ONLY !== "1") return;
    const id = window.setInterval(() => { if (!document.hidden) refresh(); }, 5000);
    return () => window.clearInterval(id);
  }, [refresh, enabled]);

  return { state, unavailable, refresh, apply, send };
}
