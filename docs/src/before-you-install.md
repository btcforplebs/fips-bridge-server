# Before you install

Read this page first. It takes about five minutes, and it tells you what
you're getting, what you need, what the installer will do, and how to get
out again.

## What this gives you

Every time your phone or laptop opens a website, it first asks a DNS
server "where is example.com?". Normally your internet provider, Google
or Cloudflare answers, so they see every site you visit.

FIPS Bridge Server puts that job on a computer you control, called **the DNS server**
(or just "the server"). Once it's running:

- **Ads and trackers are blocked** on every device you add, inside apps
  too.
- **Your lookups don't go to your internet provider, Google or
  Cloudflare.** The server finds the answers itself, starting from the
  internet's root servers.
- **Only your devices can use it.** Your devices reach the server over FIPS,
  a private, encrypted mesh network, and the server only answers devices on
  its allow list.

> **What's been tested:** the server on a Mac (Docker Desktop), with an
> iPhone (the FIPS Node app) and an Android phone (the FIPS Android app)
> linking to it on the home network. Linux and Raspberry Pi servers, Windows,
> and devices away from home are built but not tested yet. After you add a
> device, check that its lookups show up in Pi-hole
> ([Quickstart, Step 7](quickstart.md#step-7-see-the-ads-disappear)).
>
> **Tor is newer.** It has been tested with Docker on an Apple Silicon Mac and
> a FIPS node standing in for a phone, opening a real `.onion` site. It has
> **not** been tried yet with the real FIPS Bridge app, on a Linux or Raspberry
> Pi server, or on an Intel or AMD computer.

It is **not** a full VPN for your browsing. Only the lookups go to the
server. The websites themselves still see your device's normal IP address.
See [Your IP address: who sees what](your-ip.md) for the full picture.

## What you need

- **A computer that stays on.** If the server is off or asleep, the devices
  you've added can't open any website until it's back. That's on
  purpose (see [If DNS stops working](#if-dns-stops-working)). See
  [Where to run it](where-to-run.md) for the options and what hardware is
  enough.
- **Some time**, most of it waiting. With the ready-made downloads (most
  64-bit Macs, Linux PCs and Raspberry Pis) it takes a few minutes. If it has
  to build everything itself, it takes a good while longer, especially on a
  Raspberry Pi.
- **Docker**, the free program that runs the server's software. On Linux
  (Debian, Ubuntu, Linux Mint, Raspberry Pi OS) the installer offers to
  install it for you and asks first. On a Mac or Windows PC, install
  Docker Desktop and open it once before you start
  ([how to get Docker](https://docs.docker.com/get-docker/)).
- **The FIPS app** on each phone or laptop you want to protect: FIPS Bridge on
  iPhone, iPad and Mac, the FIPS app on Android. The app gives each device
  its own key and owns its DNS setting.
- **At home, no changes to your router.** Your devices link to the server's
  address on your home network. For use away from home, see
  [Away from home](#away-from-home).

## What will happen, step by step

1. **You paste one line** into a terminal on the computer that will be the
   server. It downloads one file, `install.sh`, and runs it.
2. **It checks Docker** is installed and running (on Linux, if it is
   missing, it asks whether to install it), and that the ports it needs on
   this computer are free.
3. **It unpacks a `fips-dns` folder** in the folder you ran it from.
   Running it again later refreshes that folder and keeps your password,
   settings, key and devices.
4. **It asks you for a password** for the ad-block dashboard (Pi-hole), and
   **whether to turn Tor on** for `.onion` sites. The answer is no unless you
   type `y`, and you can change it later.
5. **It downloads the ready-made software**, or builds it if it can't.
   Then it starts a handful of small programs: the FIPS mesh node, the ad
   blocker (Pi-hole), the lookup engine (Unbound) and the dashboard.
6. **The server makes its own FIPS key**, which gives it an ID (`npub1…`)
   and a mesh address (`fd…`). It keeps them from then on.
7. **It shows the ID, the mesh address and the address devices link to**,
   and asks you to paste each device's ID to allow it. You can skip this and
   use the dashboard instead.
8. **It prints "Done"** and the dashboard address, `http://localhost:8080`.
9. **You set up each device** in its FIPS app (add the server as a peer,
   add its npub under DNS provider) and allow it on the server. Nothing gets DNS
   from the server until it's on the allow list.

The server starts again by itself whenever the computer restarts, as long
as Docker starts with it. Docker Desktop on a Mac or Windows PC has a
setting for this.

## Away from home

At home, a device links to the server's address on your home network, such
as `192.168.1.20`, port 21210 (UDP). Nothing on your router changes.

Away from home, the device must still reach the server over UDP port 21210.
That works when:

- the server is on a **VPS** (its port 21210 is reachable from the internet),
  or
- you **forward UDP port 21210** on your home router to the server, and give
  the device's app an address that works from outside.

Otherwise the device can't reach the server while you're out, and because
DNS fails closed, it can't open websites until you're home or you turn its
DNS provider off. This away-from-home setup is built but not tested yet.

The port is FIPS's encrypted listener. It only talks to nodes that complete
an encrypted handshake, and only devices on the allow list get DNS answers.
It is not an admin page.

## How to undo it

The commands below assume you ran the installer in your home folder, so
the server lives in `~/fips-dns`. If you ran it somewhere else, use that
folder instead. The one-line uninstaller in the main README does steps 2 to
4 for you.

Do these in order. Step 1 matters: if you remove the server while your
devices are still told to use it, they can't open websites.

1. **On each phone or laptop, turn off the DNS provider** in the FIPS app
   (and remove the server as a peer if you like).
2. **If you turned on whole-house DNS** (`dns-lan.sh`), change your
   router's DNS setting back first, then run
   `bash scripts/dns-lan.sh off` in the `fips-dns` folder.
   Otherwise everyone on your Wi-Fi loses DNS when the server goes.
3. **Stop the server.** In a terminal on the server:

   ```bash
   cd ~/fips-dns && docker compose down
   ```

   To also delete its data (your Pi-hole settings) and images, use
   `docker compose down -v --rmi all` instead. That can't be undone.
4. **Delete the `fips-dns` folder** and `install.sh` if you want them gone.
   That deletes the server's FIPS key and allow list too; a new install gets
   a new ID and mesh address.

## If DNS stops working

The commands here also assume the server lives in `~/fips-dns`.

If your devices suddenly can't open any website, the server is most likely
off, asleep or out of reach. This is deliberate. When the server can't be
reached, your devices stop looking up sites instead of quietly going back to
your internet provider, so your lookups are never handed to someone else
without you noticing.

- **Need a device back online right now?** Turn off the DNS provider in that
  device's FIPS app. It goes back to normal DNS straight away.
- **Away from home?** The device may not be able to reach the server at all
  (see [Away from home](#away-from-home)).
- **Using whole-house DNS?** Set your router's DNS back to automatic to get
  the house back online while you fix it.
- **Wake or turn on the server,** then wait a minute.
- **Still broken?** On the server, run:

  ```bash
  cd ~/fips-dns && docker compose up -d
  ```

  then, after a minute, the health check:

  ```bash
  bash ~/fips-dns/scripts/healthcheck.sh
  ```

  It says what's down and how to fix it. Red right after a start is normal.
  Give it another minute.

More fixes are in the [Quickstart's troubleshooting
section](quickstart.md#if-something-goes-wrong) and
[Gotchas & Troubleshooting](gotchas.md).

## Next

- [Where to run it](where-to-run.md): your own always-on computer, your
  laptop or a rented server (VPS), with hardware and prices.
- [Your IP address: who sees what](your-ip.md)
- [Quickstart](quickstart.md): the install, step by step.
