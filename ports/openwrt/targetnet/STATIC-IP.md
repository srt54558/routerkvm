# Static target IPv4 addresses

The optional `static_ips` object in `/opt/routerkvm/config/target-net.json` maps configured slot IDs to IPv4 addresses, for example:

```json
{"enabled":true,"slots":["default"],"ports":[443],"static_ips":{"default":"10.20.10.14"}}
```

Choose an unused address within the configured management subnet and outside its DHCP pool. Addresses must be canonical IPv4, unique across configured slots, and cannot be the management address, a network or broadcast address, or a gateway visible in the host or slot routing table. An invalid plan fails closed. Gateway validation uses the routing tables available at validation time; it cannot detect an unlisted gateway or another host already using an address. Slots omitted from `static_ips` continue to use DHCP. Static slots use the same validated address publication and cleanup as DHCP slots, without running a DHCP client. Restart the target-network service after changing the file.
