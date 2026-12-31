**Expansion build:** use [Home Assistant and MQTT settings](HOME-INTEGRATIONS.md) for the UI, optional per-target entities, commands, and safety rules. Below is the original telemetry-only configuration retained for compatibility; it describes the earlier profile.

# RouterKVM and Home Assistant

MQTT is off by default. To enable it, create /opt/routerkvm/config/mqtt.json as root, set ownership to 0:64183 and mode 0640, then restart only /etc/init.d/routerkvm. Remove the file and restart the app to disable. The service publishes capture statistics and optional Home Assistant sensor discovery. It never subscribes to commands or publishes frames.

Use a literal broker IPv4 address in the management subnet. Authentication requires TLS and a trusted certificate valid for the broker IP. Use a unique base topic for each installation. Unknown keys are rejected.

```json
{
  "enabled": true,
  "broker": "192.168.8.10",
  "port": 8883,
  "use_tls": true,
  "username": "routerkvm",
  "password": "replace-me",
  "base_topic": "routerkvm/routerkvm-living-room",
  "ha_discovery": true,
  "ha_discovery_prefix": "homeassistant",
  "interval_seconds": 10
}
```

| Field | Type | Default | Rules |
| --- | --- | --- | --- |
| `enabled` | bool | `false` | Safe default. Disabled configs need not contain valid broker details. |
| `broker` | string | required when enabled | Literal IPv4 unicast address only. Must fall inside the app's management LAN (`a.lan`, platform subnet). Hostnames, IPv6, IPv4-mapped IPv6, zones, loopback, unspecified, multicast, link-local, network and broadcast addresses are rejected. |
| `port` | int | `1883` (plain) / `8883` (TLS) | `1..65535`. |
| `use_tls` | bool | `false` | Verified TLS 1.2+ when true. Required for credentials. |
| `username` / `password` | string | empty | Must be set together, max 256 bytes each, valid UTF-8 without NUL. Allowed only with `use_tls: true`. |
| `base_topic` | string | `routerkvm/<deviceId>` | 1–128 chars per validated topic rules: `/`-separated segments of 1–64 chars from `[A-Za-z0-9_.-]`; no leading/trailing `/`, empty segment, wildcard or `$`. |
| `ha_discovery` | bool | `true` | Enables retained Home Assistant discovery configs. |
| `ha_discovery_prefix` | string | `homeassistant` | Same topic validation as `base_topic`, max 64 chars. |
| `interval_seconds` | int | `10` | `5..300`. |
