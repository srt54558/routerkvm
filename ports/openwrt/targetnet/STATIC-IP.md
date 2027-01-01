# Changing a console address

Use the console's **Settings → Targets & monitors → Network**, or its address settings in the router's management directory. Select **Automatic (DHCP)** if GL.iNet should choose or reserve the IP. Use the displayed KVM MAC for that reservation. The KVM name supplies the DHCP hostname, whereas the stable hardware address depends on the installation identity and immutable computer ID, not on its name or requested IP.

For **Manual**, use a free IPv4 in the management subnet outside the DHCP pool. Do not select the router, gateway, broadcast, network, or another computer's address. The supervisor tests for conflicting ARP replies before assigning a static address; this cannot detect a powered-off machine that uses the same address. Static addresses do not send a DHCP hostname or follow a router-side reservation.

After **Apply**, open the new console, verify the certificate against the authenticated manager, and confirm the new address. The previous address policy returns automatically after 120 seconds if not confirmed. You can also revert immediately from the directory. Reverting a DHCP setting restores DHCP, not a guarantee of its previous lease. No router DHCP leases or system configuration files are edited.

Previously configured addresses in the r9 root-owned `target-net.json` are inherited without changing the existing file. New preferences are written by the app and validated again by the isolated networking supervisor. No manual JSON editing or service reboot is needed. The public manager address remains stable if any lease is unavailable.
