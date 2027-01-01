# One IP per KVM

**The router address is a directory and recovery page, never a KVM viewer.** Start at `https://<router-IP>:9443/` on the management LAN. Sign in, change the generated first-login password on a new install, then enroll or select a computer. Use the directory even if an address has changed or no console can start. Do not expect HDMI, HID, bearer API or a combined viewer on this URL.

The previous combined all-computers viewer is removed, including during outages. Temporary profiles previously depended on that fallback and do not have a safe dedicated identity; instead add a separate saved KVM, or change its USB pairing. If an old temporary override is present, restore the parked target through the manager. Do not silently map an old target token onto a new computer.

A saved computer has one immutable slot ID, one app-derived locally administered unicast MAC and its own HTTPS endpoint on port 443. Renaming a computer, changing addresses, renewing DHCP or adding its second monitor does not create a new MAC. Deleting its identity/reinitializing the whole installation is not an address change; retain the identity backup if restoring an installation. A physical cable/card is paired by USB topology, not by its presentation order.

## Choosing the address

- **Automatic (DHCP)** is the default for new computers. The DHCP hostname comes from the chosen console name, normalized as a safe hostname. A GL.iNet nickname may override the displayed name; allow a lease renewal for changes. The app does not rewrite router reservations.
- For a predictable DHCP address, copy this KVM's virtual MAC from the directory/settings and make a reservation for it in your router. Leave the KVM on Automatic. A reservation for an address does **not** override a manually configured static IP. GL.iNet's exact client display and reservation UX can vary by version.
- **Manual (static IPv4)** is optional per computer. Pick an unused address inside the management subnet, not the router, gateway, network or broadcast address, and avoid the DHCP pool. A static computer does not send its name by DHCP. R9 upgrades retain existing app static assignments (including the current Flint's `default=.14`) until you explicitly change them.
- Changing an address can interrupt that console session. Keep the directory open, verify the expected MAC/address/certificate identity before opening the new console, and confirm the change there. If a candidate lease or address never works, recover through the directory. No system trust changes are performed.
- Add a **computer** for an independent KVM IP. Add a **monitor** on an existing computer to keep both monitors on its current IP. Each physical capture/bridge must have one clear owner. A missing bridge is view-only; an unpaired capture is not simulated.

## Boundaries

The router must already supply suitable namespace, veth, bridge and DHCP client support. A missing prerequisite is a setup problem shown by the directory, **not** an instruction to flash firmware or a reason to run video on the router's own IP. Only the application's per-slot interfaces, short-lived lease files and app configuration are managed. It does not configure router DHCP/DNS, firewall, NAT or Wi-Fi. Rollback/removal must clean only owned network resources.

The privileged ingress passes client/destination information to a private per-slot Unix socket. The service checks peer credentials, active slot, lease, subnet, Host and TLS. The manager authenticates all inventory and pairing operations; every per-target listener confines browser and supported token requests to its bound slot. See [target bearer API](API-TARGETS.md) for role and monitor requirements. Certificates for the current address can be verified via the authenticated manager. The status of one target must not grant access to another.

## Qualification

R9 was observed serving the Flint directory at `.1:9443` and the PVE endpoint at `.14:443`. The latter was an app-level static assignment, **not evidence of an edited GL.iNet reservation**. Source-level support, test-lab DHCP reservations, and actual owner-confirmed hardware tests are recorded separately in [the checklist](../../checklist.md).
