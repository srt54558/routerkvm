import type { JsonRpcResponse } from "@hooks/useJsonRpc";

export type MqttFeatures = {
  target: string;
  monitor: string;
  alerts?: boolean;
  camera?: boolean;
  snapshot_button?: boolean;
  wake_button?: boolean;
  mode_selectors?: boolean;
};
export type MqttExtras = MqttFeatures & {
  additional_targets?: MqttFeatures[];
  interval_seconds: number;
  ha_discovery_prefix: string;
  hasSavedPassword: boolean;
};
type StockFields = {
  enabled: boolean;
  broker: string;
  port: number;
  username: string;
  password: string;
  base_topic: string;
  use_tls: boolean;
  enable_ha_discovery: boolean;
};
type Settings = StockFields & { router: MqttExtras };
const path = "/routerkvm/integrations/mqtt";
function featureFields(f: MqttFeatures) {
  return {
    target: f.target,
    monitor: f.monitor,
    alerts: !!f.alerts,
    camera: !!f.camera,
    snapshot_button: !!f.snapshot_button,
    wake_button: !!f.wake_button,
    mode_selectors: !!f.mode_selectors,
  };
}
// The original MQTT settings page has one form and one save operation. Translate
// its calls at the transport boundary; never send a redacted password back.
export async function sendRouterMqtt(
  method: string,
  params: unknown,
  callback?: (resp: JsonRpcResponse) => void,
): Promise<boolean> {
  try {
    let result: object;
    if (method === "getMqttSettings" || method === "getMqttStatus") {
      const response = await fetch(path, { cache: "no-store" });
      if (!response.ok) throw Error("Could not read MQTT settings");
      const data = await response.json();
      const c = data.config;
      const useTLS = c.broker || c.port ? c.use_tls !== false : true;
      result =
        method === "getMqttStatus"
          ? { connected: data.status?.connected === true }
          : {
              enabled: !!c.enabled,
              broker: c.broker ?? "",
              username: c.username ?? "",
              password: "",
              port: c.port || (useTLS ? 8883 : 1883),
              use_tls: useTLS,
              base_topic: c.base_topic ?? "",
              tls_insecure: false,
              enable_ha_discovery: c.ha_discovery ?? true,
              enable_actions: false,
              enable_keyboard_macros: false,
              debounce_ms: 500,
              router: {
                ...featureFields({
                  ...c,
                  target: c.target || "default",
                  monitor: c.monitor || "primary",
                }),
                interval_seconds: c.interval_seconds || 10,
                ha_discovery_prefix: c.ha_discovery_prefix || "homeassistant",
                additional_targets: c.additional_targets ?? [],
                hasSavedPassword: data.hasPassword === true,
              },
            };
    } else if (method === "testMqttConnection" || method === "setMqttSettings") {
      const { settings: s } = params as { settings: Settings };
      const r = s.router;
      const config = {
        ...featureFields(r),
        additional_targets: r.additional_targets,
        enabled: s.enabled,
        broker: s.broker,
        port: s.port,
        use_tls: s.use_tls,
        username: s.username,
        password: s.password,
        base_topic: s.base_topic,
        ha_discovery: s.enable_ha_discovery,
        ha_discovery_prefix: r.ha_discovery_prefix,
        interval_seconds: r.interval_seconds,
      };
      const response = await fetch(method === "testMqttConnection" ? path + "/test" : path, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ config, keepPassword: r.hasSavedPassword && !s.password }),
      });
      if (!response.ok)
        throw Error((await response.text()).slice(0, 200) || "Could not update MQTT");
      result = method === "testMqttConnection" ? { success: true } : await response.json();
    } else throw Error("Unsupported MQTT operation");
    callback?.({ id: 1, jsonrpc: "2.0", result });
    return true;
  } catch (e) {
    callback?.({
      id: 1,
      jsonrpc: "2.0",
      error: { code: -32000, message: e instanceof Error ? e.message : "MQTT request failed" },
    });
    return false;
  }
}
