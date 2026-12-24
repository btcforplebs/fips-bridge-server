# FIPS Bridge Server

**The server half of the FIPS Bridge app: your own private, ad-blocking DNS
for all your devices, and a way to open `.onion` sites if you switch it on.**

You run it in Docker on a computer you own or rent. In the FIPS Bridge app you
add its npub under **DNS provider**, and under **Tor node** if you turned Tor
on. (It used to be called FIPS DNS. The `fips-dns` folder, command, containers
and settings keep that name, so servers already running update as before.)

Every time your phone or laptop opens a website, it first asks a DNS server
"where is this site?". Normally that question goes to your internet provider,
Google or Cloudflare, and they see every site you visit.

FIPS Bridge Server moves that job onto a computer you control, called **the DNS
server** (or just "the server"). Once it's running:

- **Ads and trackers are blocked** on every device you add, inside apps too.
- **Your lookups skip your internet provider, Google and Cloudflare.** The
  server looks sites up itself, starting from the internet's root servers.
- **It can open `.onion` sites for you**, with Tor, if you turn that on. It is
  off by default. See [Tor for .onion sites](#tor-for-onion-sites).
- **Only your devices can use it.** Your phone and laptop reach the server
  over FIPS, a private, encrypted mesh network. Each device has its own key,
  and the server only answers devices you've put on its allow list.

It is not a full VPN: websites still see your device's own IP address. See
[who sees what](docs/src/your-ip.md).

> **What's been tested:** the server on a Mac (Docker Desktop), with an
> iPhone (the FIPS Node app) and an Android phone (the FIPS Android app)
> linking to it on the home network. Linux and Raspberry Pi servers, Windows,
> and devices away from home are built but not tested yet. After you add a
> device, check that its lookups show up in Pi-hole
> ([Quickstart, Step 7](docs/src/quickstart.md#step-7-see-the-ads-disappear)).
>
> **Tor is newer.** It has been tested with Docker on an Apple Silicon Mac and
> a FIPS node standing in for a phone, opening a real `.onion` site. It has
> **not** been tried yet with the real FIPS Bridge app, on a Linux or Raspberry
> Pi server, or on an Intel or AMD computer.

## Read this before you install

**[Before you install](docs/src/before-you-install.md)** is a five-minute
read. In short:

- **What you need:** a computer that stays on, Docker, and the FIPS app on
  each phone or laptop (FIPS Bridge on iPhone, iPad and Mac; the FIPS app on
  Android).
- **If the server is off, asleep or out of reach, your devices can't open
  websites** until it's back. That's on purpose: it never quietly hands your
  lookups to someone else. Turning off the DNS setting in a device's FIPS app
  gets that device back online straight away.
- **At home, nothing to change on your router.** Away from home, a device can
  only use the server if it can reach it over UDP port 21210: run the server
  on a VPS, or forward that one UDP port on your router. Otherwise the device's
  DNS fails closed while you're out. See
  [Where to run it](docs/src/where-to-run.md).
- **Undoing it** is one line too. Turn off the DNS setting in each device's
  FIPS app first, so your devices aren't left without DNS. If you use
  whole-house DNS, change your router back too. See
  [How to undo it](#how-to-undo-it).

## Where to run it

| | At home, always-on computer | At home, on your laptop | On a VPS (rented server) |
|---|---|---|---|
| Examples | Raspberry Pi 4/5, Mac mini, old PC | The laptop you use | DigitalOcean, Akamai/Linode, Vultr, OVHcloud |
| Works when you're away | Only if you forward UDP 21210 on your router | Only while the laptop is awake and reachable | Yes |
| Outside world sees | Your home IP | Your home IP | The VPS's IP |
| Cost | Hardware once | Nothing | About $5 to $12 a month |

**A home computer that stays on is the recommended setup.** A laptop works
for trying it out, but when it sleeps every device you've added stops
opening websites. Hardware minimums, Raspberry Pi storage advice (use a 64 GB
card, not 32 GB) and prices checked on 2026-10-15 are in
**[Where to run it](docs/src/where-to-run.md)**.

## Install

On a Mac or Windows PC, install [Docker](https://docs.docker.com/get-docker/)
first and open it once. On Linux (Debian, Ubuntu, Linux Mint, Raspberry Pi
OS) the installer offers to install Docker for you and asks first. Open a
terminal on the computer that will be the server and paste this one line:

```bash
rm -f install.sh && curl -fsSLO https://raw.githubusercontent.com/btcforplebs/fips-bridge-server/main/scripts/install.sh && bash install.sh
```

The `rm -f` clears out an `install.sh` left from an earlier install (even
one that `sudo` made), so the fresh copy can always be saved. Paste the same
line again later to update the server.

### Check it before you run it

Each release publishes `install.sh` with its SHA-256 hash and a signature.
To run exactly a released version and have your computer check it first, take
the tag of the latest release from the
[Releases page](https://github.com/btcforplebs/fips-bridge-server/releases) and put
it in place of `vX.Y.Z`:

```bash
rm -f install.sh install.sh.sha256 && curl -fsSLO https://github.com/btcforplebs/fips-bridge-server/releases/download/vX.Y.Z/install.sh && curl -fsSLO https://github.com/btcforplebs/fips-bridge-server/releases/download/vX.Y.Z/install.sh.sha256 && shasum -a 256 -c install.sh.sha256 && bash install.sh
```

The hash file comes from the same place as the installer, so it catches a
broken download, not a swapped release. To check that the files were built by
this repository's release workflow, run the steps one at a time instead (needs
the [GitHub CLI](https://cli.github.com)): the two `curl` downloads above, then

```bash
gh attestation verify install.sh --repo btcforplebs/fips-bridge-server
```

and only when that succeeds, `bash install.sh`.

If the check prints anything but `install.sh: OK`, nothing runs. The hash is
also in that release's notes. On Linux, `sha256sum -c` does the same as
`shasum -a 256 -c`. The first release has not been published yet; until it is,
use the line above.

### What the installer does

It unpacks everything into a `fips-dns` folder next to where you ran it, asks
you to pick a password (for Pi-hole, the ad-blocking dashboard), then sets
everything up. When ready-made copies of the software exist for your computer
(most 64-bit Macs, Linux PCs and Raspberry Pis), it downloads them and the
first install takes a few minutes. Otherwise it builds the software itself,
which takes a good while longer, especially on a Raspberry Pi. Either way,
let it run.

To build from source even when a ready-made copy exists, run
`FIPS_DNS_BUILD_FROM_SOURCE=1 bash install.sh` instead.

At the end, in the terminal, it shows this server's **ID** (`npub1…`), its
**mesh address** (`fd…`) and the address your devices link to, then asks you
to paste your first device's ID. You can do that now or press Enter and use
the dashboard later (see [Add a device](#add-a-device)). Run it again any
time from the `fips-dns` folder with `docker compose exec hub /hub setup`. A
scripted install (no terminal, or `FIPS_DNS_SKIP_SETUP=1`) skips it.

When it says **Done**, open a web browser **on that same computer** and go to:

**http://localhost:8080**

> The dashboard only opens on the server itself, not from another computer.
> That's on purpose: it keeps strangers on your network out of it.

The dashboard shows whether DNS is answering, this server's ID and mesh
address (with a QR code your phone's app can scan), how devices link to
it, the list of allowed devices, and links to Pi-hole and these docs.

The full step-by-step walk-through is the
[Quickstart](docs/src/quickstart.md).

### A server with no screen (like a Raspberry Pi)

If you installed over SSH, or the server has no desktop, you can open the
dashboard to your home network, behind a password (at least 8 characters).
In the `fips-dns` folder, run:

```bash
bash scripts/hub-lan.sh on    # open it to your home network (asks for a password)
bash scripts/hub-lan.sh off   # back to this computer only, no password
bash scripts/hub-lan.sh url   # print the addresses again
```

It prints the address to open from your laptop or phone on the same Wi-Fi,
such as `http://192.168.1.20:8080`. Every page then asks for that password,
because the dashboard can add devices to the allow list. On Linux (a
Raspberry Pi, a Linux server) it also refuses any request from outside your
home network, even with the password. On Docker Desktop (a Mac or Windows
server) it can't tell where a request came from, so the password is the only
guard there. Pick a long one, and never forward the dashboard's port on your
router. The password crosses your home network unencrypted (plain `http`).

Pi-hole's own admin page stays on the server only
(`http://localhost:8053/admin`), whatever you choose here.

On a VPS, don't open the dashboard to the network. Reach it through SSH
instead: see [Where to run it](docs/src/where-to-run.md#on-a-vps).

### A server that already runs FIPS (host mode)

A cloud server that is already a FIPS node (`fips.service`, `fips0`) gets
DNS beside its node instead of a second one. Its firewall, ufw, is the gate:
it must be active and drop incoming by default.

```bash
curl -fsSLO https://raw.githubusercontent.com/btcforplebs/fips-bridge-server/main/scripts/install.sh
sudo bash install.sh --host-node            # Pi-hole + Unbound (blocking, query log)
sudo bash install.sh --host-node --lite     # Unbound alone, no blocking
```

It unpacks into `./fips-dns`, backs up `/etc/ufw`, and starts the
containers on the host network (`docker-compose.host.yml`): Pi-hole on
`fips0` only, Unbound on loopback (or, `--lite`, Unbound alone on the node's
mesh address, never on the public interface). No FIPS container and no
dashboard, and no Tor switch. It never reads or changes `/etc/fips/fips.yaml` and never restarts
`fips.service`, so set this in `/etc/fips/fips.yaml` yourself and restart
`fips.service` once:

```yaml
node:
  session:
    idle_timeout_secs: 900   # match the FIPS Bridge app; the 90 s default drops a quiet phone's DNS
```

On a first run it adopts any ufw rules commented
`fips-dns allow` into `cfg/allow.list`, so nobody loses DNS. Then:

```bash
fips-dns addr                          # this server's npub for friends' DNS provider (+ QR)
fips-dns status                        # node up?, DNS on fips0?, Full/Lite, how many allowed
fips-dns allow npub1... "Sam's phone"
fips-dns list
fips-dns remove "Sam's phone"
fips-dns help                          # every command
```

`fips-dns` adds or deletes ufw rules for that device's mesh address on
port 53 and nothing else. `fips-dns-allow.service` keeps the rules in step
with `cfg/allow.list` if it is edited by hand. Pi-hole's admin page is on
the server's loopback: `ssh -L 8053:127.0.0.1:8053 root@<server>`, then
`http://localhost:8053/admin`.

### Where FIPS ends and DNS begins

FIPS carries a lookup from the device to the server, encrypted, and stops
there. From the server on it is ordinary DNS: Unbound asks the root, TLD and
site name servers itself, in plain DNS, **from the server's own internet
address**. So the IP that name servers and "which resolver am I using" tests
(dnscheck.tools) see is the server's: a friend on your home server shows
your home IP, and a friend on a rented server shows that server's IP. Point
friends at a rented server, not your home. Unbound sends no part of the
asker's own IP onward (no ECS). Whoever runs the server can read every
allowed device's lookups in Pi-hole's log, so a friend on your server is
trusting you with that. More in [Your IP address](docs/src/your-ip.md).

## Add a device

Each device runs the FIPS app, which gives it its own key (an `npub1…` ID).
Adding a device takes five steps:

1. **Install the app** on the device: FIPS Bridge on iPhone, iPad and Mac,
   the FIPS app on Android.
2. **In the app, add this server as a peer:** its ID (`npub1…`) and its
   address with port `21210`, over UDP. At home that's the server's address
   on your home network, such as `192.168.1.20:21210`. The dashboard and the
   terminal setup both show the ID and the address.
3. **In the app, add this server's npub under DNS provider**, and under **Tor
   node** too if Tor is on. An app that asks for an address instead wants this
   server's **mesh address** (`fd…`), port 53.
4. **On the server, allow the device.** Paste the device's ID into
   **Add a device** on the dashboard, give it a name and confirm. Or, in the
   `fips-dns` folder:

   ```bash
   ./fips-dns allow npub1... "My phone"     # or a fips:npub1...?name=... link
   ./fips-dns list                          # LIVE yes = the firewall lets it in
   ./fips-dns remove "My phone"             # by name, npub or mesh address
   ```

   It waits until the firewall shows the change. The list is
   `cfg/allow.list` (`<npub> <name>` per line; a line can also start with a
   device's exact mesh address `fd…` when you don't have its npub).
   `bash scripts/allow.sh add|list|remove` still works too.

5. **Check it works.** Browse a little on the device, then open Pi-hole on
   the server (`http://localhost:8053/admin`) and look for the device's
   lookups in the query log
   ([Quickstart, Step 7](docs/src/quickstart.md#step-7-see-the-ads-disappear)).

The allow list is the only thing that decides who may ask this server for
DNS. A device that isn't on it can link to the server but gets no answers.

**Away from home**, the address in step 2 has to be reachable from wherever
the device is. A VPS is; a home server is only if you forward UDP port 21210
on your router to it. If the device can't reach the server, its DNS fails
closed: no websites until it can, or until you turn its DNS provider off.

## Tor for .onion sites

Off by default. Switch it on from the dashboard, or in the `fips-dns` folder:

```bash
./fips-dns tor on       # the first connection can take a minute or two
./fips-dns tor status
./fips-dns tor off      # stops Tor and closes its port
```

Then add this server's npub under **Tor node** in the FIPS Bridge app.

- **Only `.onion` sites work through it.** It refuses normal websites, so
  nobody can use your server as a way out to the internet.
- **Only devices on your allow list can use it.** Remove a device and it loses
  Tor along with DNS, including connections it had open.
- **The port (9051) is on the server's mesh address only**, never on your home
  network or the internet.
- **DNS doesn't depend on it.** With Tor off or broken, lookups work as before.

More in [Tor for .onion sites](docs/src/tor.md).

## DNS for the whole house (no app needed)

Your router can hand the server out as DNS to everything on your home Wi-Fi:
TVs, guests, anything that can't run the FIPS app. Off by default. In the
`fips-dns` folder on the server, run:

```bash
bash scripts/dns-lan.sh on      # start, test a lookup, then print the router steps
bash scripts/dns-lan.sh status  # is it on, and does a lookup through it work?
bash scripts/dns-lan.sh off     # stop (change your router back FIRST)
```

- **Use a Linux server for this, like a Raspberry Pi.** On a Mac or Windows
  server (Docker Desktop) the server can't tell your home network from the
  internet, and Pi-hole sees the whole house as one device. So the script
  refuses there unless you run it with `FIPS_DNS_LAN_DESKTOP=1`.
- **It prints the router steps.** Reserve the server's address in the
  router, then put that address in the router's DNS setting. Leave the
  second DNS empty. Never use Google or Cloudflare there: devices quietly
  use them and skip the blocking.
- **If the server is off, nobody in the house can load websites.** Keep it
  on.
- **Never forward port 53 on your router.**
- **Turning it off:** change your router's DNS back **first**, then run
  `dns-lan.sh off`. Otherwise the house loses DNS straight away.

## Everyday use

- **See what's being blocked:** open Pi-hole on the server
  (`http://localhost:8053/admin`, also linked from the dashboard). You'll see
  every blocked ad and tracker, per device.
- **A site is broken?** In Pi-hole, add it to Pi-hole's allow list. (That's
  Pi-hole's list of domains to let through. The list of *devices* allowed to
  use the server is on the dashboard.)
- **Remove a device** you no longer use from the dashboard's device list, or
  with `bash scripts/allow.sh remove npub1...`.
- **Read the guide:** the dashboard's Docs link opens the plain-language
  guide (on GitHub). To keep a copy on the server for reading offline, add
  `COMPOSE_PROFILES=docs` to `fips-dns/.env` and run `docker compose up -d`
  there; it opens at **http://localhost:8081**.

## If DNS stops working

- **The server is probably off or asleep**, or the device can't reach it
  (away from home with no forwarded port, say). Wake it and wait a minute.
- **Need a device online right now?** Turn off the DNS provider in that
  device's FIPS app.
- **Still broken?** On the server, inside the `fips-dns` folder (it's in
  the folder you ran the installer from, usually your home folder), run
  `docker compose up -d`, wait a minute, then
  `bash scripts/healthcheck.sh`. It tells you what's down and how to fix it.
  `bash scripts/dns-check.sh` asks Pi-hole for a name and an ad domain and
  says plainly whether it answers.

More in [Before you install](docs/src/before-you-install.md#if-dns-stops-working).

## How to undo it

First, **turn off the DNS provider in the FIPS app on each device** that uses
this server, or they can't open websites once it's gone. If you use
whole-house DNS, change your router's DNS setting back too. Then, in a
terminal on the server, in the folder you ran the installer from (usually
your home folder), paste this one line:

```bash
rm -f uninstall.sh && curl -fsSLO https://raw.githubusercontent.com/btcforplebs/fips-bridge-server/main/scripts/uninstall.sh && bash uninstall.sh
```

It says what it will do and asks once before changing anything. In order:

1. Turns **whole-house DNS off**, if it was on.
2. Prints this server's **ID** (`npub1…`), so you can find it and remove it
   from each device's FIPS app (the peer and the DNS setting).
3. Stops the server and deletes its data and images
   (`docker compose down -v --rmi all`). That can't be undone.
4. Deletes the `fips-dns` folder, including the server's FIPS key. A new
   install gets a new ID and mesh address.

`bash uninstall.sh --yes` does the same without asking. Docker stays
installed. The step-by-step version by hand is in
[Before you install](docs/src/before-you-install.md#how-to-undo-it).

## Good to know

- **Each device's owner is in charge of that device.** Someone can turn the
  DNS provider off in their own app. It protects people who want it; it
  doesn't police them.
- **Running the installer again is safe.** It refreshes the server's files
  and keeps your password, settings, key and allowed devices.

## Not in this version

Earlier NostrVPN-based versions of this project did some things this one
doesn't. They depended on that VPN, and stock FIPS works differently:

| Earlier versions had | Now |
|---|---|
| A private VPN mesh run by the server, with its own control panel | Stock FIPS. Each device runs its own FIPS app and links to the server directly. |
| Join links and QR join requests | You add the server as a peer in the device's app, and paste the device's ID into the server's allow list. |
| A **network DNS switch** on the dashboard that moved every device at once | None. Each device's FIPS app owns its own DNS setting; turn it on or off there. |
| Joining a second DNS server to the first | None yet. One server per set of devices. |
| The dashboard from your phone over the mesh | The dashboard is on the server only, or on your home network with `hub-lan.sh`. |
| The VPN control panel through the dashboard on your home network | Gone with the control panel. |

---

## For the technically curious

### How it fits together

```
 ┌──────────────────────────── docker compose ────────────────────────────┐
 │                                                                        │
 │   one network namespace, held by fips-dns-netns                        │
 │  ┌──────────────────────────────────────────────────────────────────┐  │
 │  │ netns owner: loads fips.nft (default-deny) + fips.d/*.nft,       │  │
 │  │              reloads within ~2 s when the allow set changes      │  │
 │  │                                                                  │  │
 │  │  ┌────────────┐  fips0 :53  ┌─────────┐ 127.0.0.1 ┌──────────┐   │  │
 │  │  │ fips daemon│────────────►│ Pi-hole │──────────►│ Unbound  │───┼──┼──► root
 │  │  │ (stock,    │             │ filter  │   :5335   │recursive │   │  │    servers
 │  │  │  TUN fips0)│◄────────────│ + stats │           │ DNSSEC   │   │  │
 │  │  └─────▲──────┘ .fips names └────▲────┘           └──────────┘   │  │
 │  │        │        [::1]:5354       │ eth0 10.232.53.10:53          │  │
 │  └────────┼─────────────────────────┼───────────────────────────────┘  │
 │           │                    ┌────┴─────────────┐                    │
 │           │                    │ hub :8080        │ (writes allow.list │
 │           │                    │ dns-lan (opt.)   │  + dns-allow.nft)  │
 │           │                    └──────────────────┘                    │
 └───────────┼────────────────────────────────────────────────────────────┘
             │ FIPS over UDP 21210 (encrypted; only allow-listed devices get DNS)
     ┌───────┴────────┬────────────────┐
   phone           laptop           tablet       ← each runs a FIPS app with
                                                   this server as DNS provider
```

**Chain:** device → FIPS (encrypted, UDP 21210) → nft allow set → Pi-hole
(filtering) → Unbound (recursive, straight from the root servers,
DNSSEC-validated). No Google, no Cloudflare, no coordination server.

### What's inside

- **FIPS** — the encrypted mesh link between your devices and the server.
  Stock [jmcorgan/fips](https://github.com/jmcorgan/fips), pinned.
- **Pi-hole** — blocks ads and trackers, and shows you stats.
- **Unbound** — looks sites up straight from the internet's root servers and
  checks they haven't been tampered with (DNSSEC).
- **Tor** — opens `.onion` sites for allowed devices. Off until you switch it on.
- **The hub** — the dashboard at `localhost:8080`, the terminal setup, and
  the device allow list.

### Manual install (with git)

Prereqs: Docker with the compose plugin and a host with `/dev/net/tun`.

```bash
git clone https://github.com/btcforplebs/fips-bridge-server.git && cd fips-bridge-server
cp .env.example .env          # set PIHOLE_PASSWORD at minimum
docker compose up -d --build  # first build compiles FIPS from source
docker compose exec hub /hub setup
```

To use the ready-made images instead of building every service, add this
line to `.env` before `docker compose up -d --build`. Every later
`docker compose` command in the folder then uses the same images:

```bash
COMPOSE_FILE=docker-compose.yml:docker-compose.prebuilt.yml
```

The FIPS key is made on first start in `cfg/fips/` (`fips.key`, `fips.pub`;
gitignored and kept across restarts and updates). The allow list lives in
`cfg/allow.list`, one `npub1… name` per line.

### Design notes

- **A namespace holder owns the network.** `fips-dns-netns` holds the network
  namespace and does nothing else: it loads the firewall and watches the
  allow set. The FIPS daemon, Pi-hole, Unbound and Tor all join it. So restarting
  the FIPS daemon never strands Pi-hole or Unbound in a dead namespace.
- **Joiners rejoin on their own.** If the holder itself restarts, each
  joiner's healthcheck notices its namespace is gone and exits, and its
  restart policy brings it back inside the new one.
- **Default-deny firewall.** The holder loads upstream FIPS's own
  `fips.nft` (from `packaging/common/fips.nft` at the pinned commit), which
  drops everything on `fips0` that a drop-in doesn't allow. The hub writes
  one drop-in, `cfg/fips/fips.d/dns-allow.nft`, with the mesh address of
  each allowed device (`fd` + the first 15 bytes of the SHA-256 of its
  public key) and allows DNS (UDP and TCP 53), plus Tor (TCP 9051) while it is on, from that set only. An empty
  list allows nobody. The holder checks the file with `nft -c` and loads it
  within about 2 seconds of a change. The hub never needs the Docker socket.
- **Pi-hole binds `fips0` and the internal `eth0` only** (dnsmasq
  `bind-dynamic`, so it follows `fips0` when the daemon brings it up). The
  internal address, `10.232.53.10:53` on the `fips-dns-net` bridge, is how
  the hub and whole-house DNS reach it; nothing publishes port 53 from the
  namespace. `.fips` names go to the daemon's own resolver on `[::1]:5354`.
- **Unbound is loopback only** (`127.0.0.1@5335`), recursive from the root
  servers with DNSSEC validation and no forwarders. Pi-hole is its only
  client.
- **Tor is a separate container** (`fips-dns-tor`) that is always up and runs no
  Tor process until `cfg/tor/switch` says `on`. It joins the same namespace,
  nothing depends on it, and it can read only `cfg/tor/`, not the server's key.
- **Stock FIPS, no source changes.** The daemon is
  [jmcorgan/fips](https://github.com/jmcorgan/fips) at v0.6.0 (commit `adff28a10`),
  built from source. `scripts/check-pins.sh` fails if anything is unpinned,
  and `make-installer.sh` won't build an installer until it passes.
- **Published ports:** UDP 21210 (FIPS, for devices), `127.0.0.1:8053`
  (Pi-hole admin), `127.0.0.1:8080` (dashboard; your home network only with
  `hub-lan.sh on`), and port 53 on your home network only with
  `dns-lan.sh on`. Tor's port 9051 is never published.

### Honest caveats

- **Fail-closed.** If the server is down or out of reach, every device
  pointed at it can't look anything up until it's back or its owner turns
  the DNS provider off. One server is one point of failure.
- **Away from home** the server must be reachable over UDP 21210 (a VPS, or a
  forwarded port at home). Otherwise devices fail closed while away.
- **The allow list is the only access control.** Any device on it can use the
  server's DNS, and Tor while it is on; anything else that links over FIPS gets
  neither.
- **There's no network-wide DNS switch.** This server can't turn DNS on or
  off for your devices; each device's FIPS app owns that setting.
- **The ready-made images** (`docker-compose.prebuilt.yml`) are built by this
  repo's CI from the same folders an install builds (`fips/` at the pinned
  commit, `unbound/`, `tor/`, `hub/`, `docs/`), for amd64 and arm64, and pinned by
  digest. Trusting them means trusting this repo's GitHub Actions build. If
  you'd rather not, build from source (`FIPS_DNS_BUILD_FROM_SOURCE=1`).
