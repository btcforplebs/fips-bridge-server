# Tor for .onion sites

A `.onion` site lives inside the Tor network, and normal DNS can't find it.
With Tor switched on, this server opens those sites for the devices on your
allow list, so the devices don't need Tor themselves. It is **off by default**.

## Turn it on or off

- **On the dashboard:** the switch under **Tor**.
- **In a terminal**, in the `fips-dns` folder:

  ```bash
  ./fips-dns tor on
  ./fips-dns tor status
  ./fips-dns tor off
  ```

- **When installing:** answer `y` to "Turn Tor on?". A scripted install uses
  `FIPS_DNS_TOR=1` (or `0`).

The first connection to the Tor network can take a minute or two. The choice
is kept across restarts and updates.

Then, in the FIPS Bridge app on each device, add this server's npub under
**Tor node**. The device has to be on the server's allow list, the same one
DNS uses.

## What it does and doesn't do

- **Only `.onion` sites.** Tor refuses anything else on this port, so your
  server is never a way out to the normal internet for anyone.
- **Only allowed devices.** The firewall drops everyone else. When you remove a
  device, it loses Tor within a few seconds, including connections it already
  had open.
- **Only over FIPS.** The port is 9051, on the server's mesh address (`fd…`).
  It is never published on the server's own network addresses, and there is
  nothing to forward on your router.
- **DNS is separate.** With Tor off, still connecting or broken, lookups work
  exactly as before.
- **It isn't Tor Browser.** It gets you to `.onion` sites. It doesn't hide what
  makes your browser recognisable, and whoever controls the server could see
  which `.onion` sites a device opens. Use a server you trust.

A server in [host mode](https://github.com/btcforplebs/fips-bridge-server#a-server-that-already-runs-fips-host-mode)
has no Tor switch.

## If .onion sites don't open

1. `./fips-dns tor status` should say `on`. "Starting" for more than a few
   minutes usually means the server's network blocks Tor.
2. `./fips-dns list` should show the device with `yes`.
3. In the app, the server's npub must be under **Tor node**, not only under
   DNS provider.
4. `docker compose logs tor` shows what Tor itself says.

## How it works

The `fips-dns-tor` container is always up, but starts a Tor process only while
`cfg/tor/switch` says `on`. It shares the network namespace of the rest of the
stack ([Layer 3](layer-3-fips.md)), and its SOCKS port has `OnionTrafficOnly`
set. Each device and each `.onion` site gets its own Tor circuit. The container
can read only `cfg/tor/`, not the server's FIPS key.
