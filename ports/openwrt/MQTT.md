**Expansion build:** use [Home Assistant and MQTT settings](HOME-INTEGRATIONS.md) for the UI, optional per-target entities, commands, and safety rules. Below is the original telemetry-only configuration retained for compatibility; it describes the earlier profile.

# RouterKVM and Home Assistant

MQTT is off by default. To enable it, create /opt/routerkvm/config/mqtt.json as root, set ownership to 0:64183 and mode 0640, then restart only /etc/init.d/routerkvm. Remove the file and restart the app to disable. The service publishes capture statistics and optional Home Assistant sensor discovery. It never subscribes to commands or publishes frames.

Use a literal broker IPv4 address in the management subnet. Authentication requires TLS and a trusted certificate valid for the broker IP. A broker certificate signed by a private CA can be trusted with the optional CA bundle described below. Use a unique base topic for each installation. Unknown keys are rejected.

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

## Private MQTT CA (optional)

To trust a broker certificate issued by a private CA, place its PEM-encoded CA certificate (or CA bundle) at `/opt/routerkvm/config/mqtt-ca.pem` as root, for example `chown 0:64183` and `chmod 0640`. The file must be a regular, root-owned, non-executable file that is not group- or world-writable; symlinks and files over 64 KiB are rejected. A missing file keeps the default public-root-only trust.

When present and valid, the private CA is added to the built-in public roots for MQTT TLS only, for both the live worker and the **Test connection** action. The system trust store and other integrations are not changed. Certificate verification remains mandatory and is still performed for the configured literal broker IPv4 address (IP SAN); hostname/IP mismatches are rejected.

A present but unreadable, invalid, malformed, non-CA, wrong-owner or unsafe file fails closed: the connection test fails and the live MQTT worker does not connect. It never silently falls back to public roots. Changes to the CA file are picked up when the MQTT worker starts or a connection test runs; restart the app after replacing the file.

## Mutual TLS client identity (optional)

For brokers that require a client certificate, install all three root-managed files in `/opt/routerkvm/config`: `mqtt-client.crt` (PEM leaf certificate followed by any intermediate certificates), `mqtt-client.key` (one unencrypted PEM private key matching the leaf), and `mqtt-client.ip` (the exact configured broker IPv4 address, optionally followed by a newline). Set each file's owner and group to `0:64183`; use `0640` for the private key and preferably for the other files too. Files must be regular files, not symlinks, and must not be executable or group/world writable. The key must not be accessible to others. All three files must be present together; malformed, mismatched, unsafe or partial files prevent the MQTT worker and connection test from starting.

The IP binding prevents the identity from being sent to a different configured broker. The broker certificate must still verify against that IP, using public roots or the optional private CA above. Enable TLS and provide both broker username and password. There is no option to disable server verification. File changes are read when starting the worker or testing a connection; restart the app to reload them.
