# Layer 3: FIPS

FIPS is the transport and access-control layer: the encrypted link from
each device to the server, plus the firewall that decides who may ask for
DNS.

- **Stock FIPS, pinned.** The daemon is
  [jmcorgan/fips](https://github.com/jmcorgan/fips) at v0.6.0 (commit `adff28a10`),
  built from source with no changes. `scripts/check-pins.sh` fails if the
  pin drifts.
- **Every node is a key.** The server makes its key on first start
  (`cfg/fips/fips.key` and `fips.pub`, kept across restarts and updates). Its
  ID is the `npub1…` form of that key, and its **mesh address** is `fd`
  followed by the first 15 bytes of the SHA-256 of the public key. Devices
  work the same way, each with its own key in its FIPS app.
- **Devices link in over UDP.** The daemon listens on UDP 2121 inside the
  container, published on the host as `FIPS_UDP_PORT` (21210 by default).
  The server doesn't dial out to other nodes; each device adds it as a peer
  (npub plus address:21210) in its FIPS app.
- **`fips0`** is the mesh interface inside the namespace. DNS queries from
  devices arrive there, addressed to the server's mesh address, port 53.
- **`.fips` names** resolve through the daemon's own resolver on
  `[::1]:5354`; Pi-hole forwards them there.

## Who may ask: default-deny plus an allow set

- The namespace holder (`fips-dns-netns`) loads upstream's own firewall file,
  `packaging/common/fips.nft` from the pinned commit. It drops everything
  arriving on `fips0` that a drop-in doesn't allow, and it includes every
  `*.nft` file in `/etc/fips/fips.d` (the host's `cfg/fips/fips.d`).
- The hub writes one drop-in, `dns-allow.nft`, from `cfg/allow.list`: a set
  of the allowed devices' mesh addresses, and a rule accepting UDP and TCP 53
  from that set. It writes a temporary file and renames it, so the holder
  never reads half a file. An empty list writes no set at all, so the
  default-deny drops every DNS query.
- While the [Tor switch](tor.md) is on, the same file also lets the same set
  reach TCP 9051. A second small table (`fips_dns_tor`) resets Tor connections
  a device already had open when you remove it.
- The holder polls `fips.d` every 2 seconds. When a file changes it checks
  the whole rule set (`nft -c`) and only then loads it. A device you add is
  allowed within a couple of seconds; the hub never needs the Docker socket.
- Don't edit `dns-allow.nft` by hand: the hub rewrites it. Edit the allow
  list through the dashboard or `scripts/allow.sh`.

## A namespace holder, so restarts never strand anything

The FIPS daemon, Pi-hole, Unbound and Tor all join the namespace that
`fips-dns-netns` holds. The holder does nothing but keep the namespace and
its firewall alive, so restarting or updating the daemon never leaves
Pi-hole and Unbound behind in a namespace that no longer exists. If the
holder itself restarts, each joiner's healthcheck notices its namespace is
gone and exits, and its restart policy brings it back inside the new one.

## How a device points its DNS here

This server can't change a device's DNS. Each device's FIPS app owns that:

1. Add the server as a peer: its npub and `address:21210` (UDP).
2. Add its npub under DNS provider, and under Tor node if Tor is on. (An app
   that asks for an address wants the server's mesh address, port 53.)

Then allow the device on the server. See the [Quickstart](quickstart.md).

## Honest caveats

- **Fail-closed.** With the DNS provider on and the server out of reach, that
  device's lookups fail rather than leak to local DNS. Its owner can turn it off in the app to get normal DNS back.
- **Reachability away from home.** The device has to reach the server's UDP
  port from wherever it is. A VPS is reachable; a home server is only if you
  forward UDP 21210 on the router. This is built but not tested yet.
- **The allow list is the only access control for DNS and Tor.** Any device on it may
  use the server, and each device's owner decides whether it does.
