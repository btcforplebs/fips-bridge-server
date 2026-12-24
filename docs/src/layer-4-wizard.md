# Layer 4: The dashboard and allow list

The hub is the friendly front of the stack. It's one small program with three
faces: the dashboard in your browser, the setup in your terminal, and the
`allow` commands. All three edit the same allow list.

## The dashboard

Open **http://localhost:8080** in a browser on the server. It shows:

- **Status:** whether DNS answers through Pi-hole (it asks for `pi.hole` and
  for a random name, through `10.232.53.10:53`).
- **This server:** its ID (`npub1…`), its mesh address (`fd…`) and a QR code
  of the ID for the phone's FIPS app to scan.
- **How devices link:** the address and UDP port to give each device's app,
  such as `192.168.1.20:21210`. The address is the one the installer
  detected; if it's blank or wrong, use this computer's address on your home
  network.
- **Devices:** everyone on the allow list, with names and mesh addresses.
  Add one by pasting its ID and a name, then confirming. Remove one, also
  with a confirm.
- **Tor:** the switch for `.onion` sites, and whether Tor is connected. Off by
  default. See [Tor for .onion sites](tor.md).
- **Links:** Pi-hole's admin page (`http://localhost:8053/admin`) and these
  docs.

By default the dashboard opens only on the server itself, with no password.
`bash scripts/hub-lan.sh on` opens it to your home network behind a password
of at least 8 characters (`HUB_BIND` and `HUB_PASSWORD` in `.env`); the hub
refuses to start on the network without one. On Linux it also turns away
requests from outside your home network. Forms are protected against
cross-site requests.

## The terminal setup

The installer runs `/hub setup` at the end when it has a terminal. It
prints this server's ID, mesh address and "devices link to
`<address>:21210` over UDP", then asks for each device:

```text
Paste a device's npub (Enter to finish):
```

It asks for a name, shows what it will add, and adds it when you type `y`.
Press Enter on an empty line to finish. Run it again any time from the
`fips-dns` folder:

```bash
docker compose exec hub /hub setup
```

`FIPS_DNS_SKIP_SETUP=1` makes the installer skip it.

## The allow list

`cfg/allow.list` holds one device per line, `npub1… name`; `#` comments and
blank lines are ignored. Every change through the hub rewrites
`cfg/fips/fips.d/dns-allow.nft`, which the firewall picks up within about two
seconds (see [Layer 3](layer-3-fips.md)). From a terminal, in the `fips-dns`
folder:

```bash
bash scripts/allow.sh add npub1... "My phone"   # add (name optional)
bash scripts/allow.sh list                      # npub, mesh address, name
bash scripts/allow.sh remove npub1...           # remove
```

A mistyped ID is refused with a clear message. Removing a device takes away
its DNS within seconds; it doesn't touch the device itself.

## Not here

There's no switch to turn DNS on or off for your devices: each device's FIPS
app owns its DNS setting. There's no join link to approve either: you add the
server as a peer in the app, and the device's ID to the allow list.
