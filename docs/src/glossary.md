# Glossary

**DNS (Domain Name System)**: the phonebook of the internet; translates a
name like `example.com` into the numeric address a computer needs to
connect to it.

**DNS server**: in these docs, the computer you run FIPS Bridge Server on. It answers
lookups for the devices you allow.

**Recursive resolver**: a DNS server that finds the answer itself by
asking the internet's root servers, rather than forwarding the question to
someone else's server. Unbound is one.

**DNSSEC**: a cryptographic signature system for DNS answers, so a
resolver can verify an answer hasn't been tampered with in transit.

**Upstream**: the server a DNS component forwards unresolved queries to.
Pi-hole's upstream in this stack is Unbound, and only Unbound.

**FIPS**: the encrypted mesh network your devices use to reach the server.
Each device (a "node") runs a FIPS app and is known by its own key.

**npub**: a public identifier (a Nostr-style public key in readable form,
starting `npub1`). In FIPS it names a node. It's safe to share; the private
half never leaves the device.

**Mesh address**: a node's IPv6 address on the FIPS mesh, starting `fd`.
It's worked out from the node's npub (`fd` followed by the first 15 bytes of
the SHA-256 of its public key), so it never changes while the key stays.

**Peer**: another node a FIPS app links to directly. Each device adds the
DNS server as a peer: its npub plus its address and UDP port (21210).

**DNS provider**: the setting in the FIPS Bridge app that sends all of that
device's lookups to one server on the mesh, picked by its npub: this one. Some
FIPS apps call it the DNS override.

**Tor node**: the setting in the FIPS Bridge app that opens `.onion` sites
through one server on the mesh, picked by its npub. This one can do it when its
[Tor switch](tor.md) is on.

**`.onion` site**: a site that only exists inside the Tor network. Normal DNS
can't find it.

**Allow list**: the server's list of device npubs that may use it
(`cfg/allow.list`). Not to be confused with Pi-hole's allow list, which is a
list of domains to let through.

**Default-deny**: the firewall rule set that drops all traffic on the mesh
interface unless something allows it. Here only DNS from allowed devices is
allowed, and Tor from the same devices while it is on.

**Network namespace**: a container's private view of the network (its
interfaces, addresses and firewall). In this stack one holder container owns
it and the FIPS daemon, Pi-hole and Unbound all share it.

**Fail closed**: what happens when the server can't be reached: lookups
fail outright instead of silently falling back to a less private DNS server.
The opposite, "fail open," would leak queries without warning.
