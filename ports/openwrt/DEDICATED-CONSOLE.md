# Dedicated target console

Dedicated addressing is opt-in. The root-owned `config/target-net.json` selects the saved slots and port 443; the normal management console remains available when the configuration, listener, certificate, or any lease is unavailable. The implicit default profile is available when `default` is listed as a slot.

The network provisioner owns `/var/run/routerkvm/targets` (root:64183, mode 1770), creates a root-owned `<slot>.lease` containing one IPv4 address and newline, and runs the root ingress proxy. The web process creates `<slot>.sock`; the proxy sends a PROXY v1 TCP4 header followed by the unchanged TLS stream. The service validates peer UID, source subnet, destination lease and port, and closes connections when the lease or configuration changes. Client forwarding headers are not trusted.

Once all configured slots are healthy, the router address presents an authenticated directory. It lists each slot's virtual MAC, current lease, certificate fingerprint and public certificate download. Each slot has a private self-signed certificate for its current lease under app userdata; an address change renews that certificate. Verify the fingerprint through the authenticated directory before accepting a certificate in the browser. No certificate is installed into system trust automatically.

Each dedicated address confines console traffic to its own saved target and monitors. Global management and bearer APIs remain on the recovery console and are not exposed through the dedicated listener. Dedicated mode requires a completed initial account setup. Removing the opt-in configuration or losing a lease restores the management console; changing the configured slot list requires a service restart to create the new socket set.
