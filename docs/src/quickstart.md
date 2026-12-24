# Quickstart

This page takes you from nothing to ads and trackers blocked on your phones
and laptops. You don't need to have used a terminal before. Set aside about
**30 minutes**. Most of that is waiting while the computer downloads or
builds the software.

## What you're setting up

You'll turn one computer into your own **DNS server**.

Every time your phone or laptop opens a website, it first asks "where is
example.com?" Normally your internet provider, Google or Cloudflare
answers that question, and so they see every site you visit. Your server
answers it instead. On the way it drops the lookups for ads and trackers,
so they never load.

Your devices reach the server over **FIPS**, a private, encrypted mesh
network. Each device runs the FIPS app, which gives it its own key and lets
you point its DNS at the server. The server only answers devices you put on
its **allow list**.

> **What's been tested:** the server on a Mac (Docker Desktop), with an
> iPhone (FIPS Node) and an Android phone (the FIPS Android app) linking on
> the home network. Linux servers, Windows, and devices away from home are
> built but not tested yet.
>
> **Tor is newer.** It has been tested with Docker on an Apple Silicon Mac and
> a FIPS node standing in for a phone, opening a real `.onion` site. It has
> **not** been tried yet with the real FIPS Bridge app, on a Linux or Raspberry
> Pi server, or on an Intel or AMD computer.

## Before you start

- **A computer that stays on.** A Mac, a Linux machine or a small home
  server. If it's off, the devices you've added can't look up any website
  until it's back (see [If something goes wrong](#if-something-goes-wrong)).
  On a Mac, turn off sleep in **System Settings → Energy** (on a laptop,
  **Battery → Options**).
- **An internet connection.** The first run downloads all of the software.
- **Docker**, the free program that runs the server's software. On Linux
  (Debian, Ubuntu, Linux Mint, Raspberry Pi OS) you can skip this: if
  Docker is missing, the installer asks "Install it now? [Y/n]" and sets
  it up, asking for your computer password. On a Mac or Windows PC,
  install [Docker Desktop](https://docs.docker.com/get-docker/) first and
  open it once, so it's running.
- **The FIPS app** on each device you want to protect: FIPS Bridge on iPhone,
  iPad and Mac, the FIPS app on Android.

## Step 1: Open a terminal

A terminal is a window where you type or paste commands.

- **Mac:** press <kbd>⌘ Command</kbd> + <kbd>Space</kbd>, type
  `Terminal` and press <kbd>Return</kbd>.
- **Linux:** press <kbd>Ctrl</kbd> + <kbd>Alt</kbd> + <kbd>T</kbd>, or
  open **Terminal** from your apps.

A window opens with a blinking cursor. That's all you need.

## Step 2: Paste the one line

Copy this line, paste it into the terminal and press <kbd>Return</kbd>:

```bash
rm -f install.sh && curl -fsSLO https://raw.githubusercontent.com/btcforplebs/fips-bridge-server/main/scripts/install.sh && bash install.sh
```

The line does three things: it clears out any `install.sh` left from an
earlier install (even one that `sudo` made, which would otherwise stop the
new copy from being saved), downloads a fresh `install.sh` into the folder
you're in (your home folder, in a new terminal), and runs it. Paste the same
line again later to update the server.

<!-- MAINTAINERS: keep the download-then-run form: install.sh reads its own
     file to unpack the stack, so `curl ... | bash` cannot work. -->

### Optional: check the file before you run it

The installer is a single file, and all of the server's setup files are
packed inside it, so you can check it before it touches anything. Each
release publishes `install.sh` next to its fingerprint file,
`install.sh.sha256`. Take the tag of the latest release from the
[Releases page](https://github.com/btcforplebs/fips-bridge-server/releases) and put it
in place of `vX.Y.Z`:

1. Download only:

   ```bash
   rm -f install.sh install.sh.sha256
   curl -fsSLO https://github.com/btcforplebs/fips-bridge-server/releases/download/vX.Y.Z/install.sh
   curl -fsSLO https://github.com/btcforplebs/fips-bridge-server/releases/download/vX.Y.Z/install.sh.sha256
   ```

2. Check the file against its fingerprint:

   ```bash
   shasum -a 256 -c install.sh.sha256
   ```

   (On Linux, if `shasum` isn't found, use `sha256sum -c install.sh.sha256`.)

   It should print `install.sh: OK`. If it prints `FAILED`, stop. Don't
   run the file. The fingerprint catches a download that arrived damaged or
   truncated. It can't catch a swap on the download site itself, because
   both files come from there.

3. Check that it was built by this repository's release workflow (needs the
   [GitHub CLI](https://cli.github.com)):

   ```bash
   gh attestation verify install.sh --repo btcforplebs/fips-bridge-server
   ```

4. When both checks pass, run it:

   ```bash
   bash install.sh
   ```

The first release has not been published yet; until it is, use the line at
the top of this step.

### Optional: rebuild the installer yourself

`install.sh` is built from the source code, and the same code always builds
the same file, byte for byte. So you can build your own copy and check the
published fingerprint against it. This still works if the download site was
tampered with, because your copy never came from there. You need git 2.42 or
later (`git --version` shows yours).

From the folder where you downloaded `install.sh` and `install.sh.sha256`
(your home folder, say), with the same release tag:

```bash
git clone --branch vX.Y.Z https://github.com/btcforplebs/fips-bridge-server.git fips-dns-src
cd fips-dns-src
scripts/make-installer.sh
cd scripts
shasum -a 256 -c ~/install.sh.sha256
```

That last line checks the file **you** just built against the published
fingerprint. It should print `install.sh: OK`. If it prints `FAILED`, stop.
Don't run the download.

## Step 3: Choose a password

The installer asks you for a password:

```text
Pick a password for your Pi-hole admin dashboard (typing is hidden):
```

Type a password and press <kbd>Return</kbd>, then type it again to be sure
it is what you meant. **Nothing appears on screen while you type.** No dots,
no stars. That's normal. Write the password down: you'll use it to open the
ad-blocking dashboard later.

It then asks one yes-or-no question: **Turn Tor on?** That lets the devices
you allow open `.onion` sites through this server. Press <kbd>Return</kbd> for
no. You can switch it on later from the dashboard; see
[Tor for .onion sites](tor.md).

The installer only asks these the first time. If you run it again later,
it keeps your password and settings.

## Step 4: Wait while it starts

If ready-made copies of the server's software exist for your computer (most
64-bit Macs, Linux PCs and Raspberry Pis), it downloads them; that takes a
few minutes. If not, it builds them from source, which takes a good while
longer, especially on a Raspberry Pi. To build from source anyway, run
`FIPS_DNS_BUILD_FROM_SOURCE=1 bash install.sh` instead.

Either way, a lot of text scrolls past. **That's normal, and you don't need
to read it.** Leave the window open and let it finish. Later runs take
seconds, because the result is kept.

On its first start the server makes its own FIPS key. That gives it an
**ID** (`npub1…`) and a **mesh address** (`fd…`), which it keeps from then
on.

## Step 5: Allow your devices (in the terminal or the dashboard)

Just before it finishes, the installer runs the setup in the terminal. It
prints this server's ID, its mesh address and the address devices link to,
something like:

```text
This server:   npub1…
Mesh address:  fd…
Devices link to 192.168.1.20:21210 over UDP.

Paste a device's npub (Enter to finish):
```

Keep this window handy: you'll need these three things for each device in
Step 6. When you have a device's ID, paste it here, give the device a name,
and type `y` to add it. Press Enter on an empty line when you're done, or
straight away to skip and use the dashboard instead. Run the setup again any
time from the `fips-dns` folder:

```bash
docker compose exec hub /hub setup
```

When the installer is done, it prints **Done** and the dashboard address.
Open a web browser **on the same computer** and go to:

```text
http://localhost:8080
```

This is your dashboard. It shows:

- whether DNS is answering through Pi-hole,
- this server's ID and mesh address, with a QR code of the ID your phone's
  FIPS app can scan,
- how devices link to it (address and UDP port),
- the Tor switch,
- the devices on the allow list, with **Add a device** and **Remove**,
- links to Pi-hole and these docs.

It only opens on the server itself, so nobody else on your network can
reach it. **No screen on the server?** In the `fips-dns` folder, run
`bash scripts/hub-lan.sh on`. It asks for a dashboard password (at least
8 characters) and prints an address to open from a laptop or phone on the
same Wi-Fi, such as `http://192.168.1.20:8080`. `bash scripts/hub-lan.sh off`
closes it again.

Everything the installer wrote lives in a folder called `fips-dns` in the
folder you ran it from. Leave it there.

## Step 6: Add your first device

Five steps, mostly on the device:

1. **Install the app** on the device: FIPS Bridge on iPhone, iPad or
   Mac, the FIPS app on Android. It makes the device's own key; the app
   shows the device's ID (`npub1…`).
2. **In the app, add this server as a peer.** Enter the server's ID
   (`npub1…`, or scan the QR code on the dashboard) and its address with
   port 21210, over UDP, such as `192.168.1.20:21210`. At home, use the
   server's address on your home network, as shown in Step 5.
3. **In the app, add the server's npub under DNS provider**, and under **Tor
   node** too if you turned Tor on. An app that asks for an address instead
   wants the server's **mesh address** (`fd…`), port 53, not its home-network
   address.
4. **On the server, allow the device.** Paste the device's ID into the
   terminal setup, or into **Add a device** on the dashboard, give it a name
   and confirm. Or, in the `fips-dns` folder:

   ```bash
   bash scripts/allow.sh add npub1... "My phone"
   ```

   Within a couple of seconds the server starts answering that device.
   Nothing gets answers until it's on the list: that's what keeps everyone
   else out.
5. **Check it works** (Step 7).

> **Away from home**, the address you gave the app in step 2 has to be
> reachable from wherever the device is. A VPS is; a home server is only if
> you forward UDP port 21210 on your router to it. Otherwise the device's DNS
> fails closed while you're out: no websites until you're back or you turn
> its DNS provider off. This is built but not tested yet.

## Step 7: See the ads disappear

On the device you just added, browse a few websites you normally use.

Then, **on the server**, open Pi-hole: the **Pi-hole** link on the
dashboard, or `http://localhost:8053/admin`. Sign in with the password from
Step 3, and open the **Query Log**.

You'll see the device's lookups, listed under its mesh address (`fd…`), and
some of them marked **blocked**. Those are the ads and trackers that never
loaded. You're done.

If nothing from the device shows up, see
[A device was added but gets no answers](gotchas.md#a-device-was-added-but-gets-no-answers).

From here, add each of your other devices the same way (Step 6).

## Everyday use

- **You don't have to do anything.** The server starts by itself when the
  computer starts (as long as Docker does), and your devices use it as long
  as their DNS provider is on.
- **Your dashboard** at `http://localhost:8080` (on the server) shows
  whether DNS is answering and which devices are allowed, and lets you add
  or remove them.
- **Pi-hole** at `http://localhost:8053/admin` (on the server) is where you
  add blocklists, let a site through that you need, or see what each device
  looked up.
- **From a terminal**, `bash scripts/allow.sh list` shows the allowed
  devices, and `bash scripts/allow.sh remove npub1...` takes one off.

## If something goes wrong

**Devices can't open any website.** Your server is probably off, asleep or
out of the device's reach. This is deliberate: when the server can't be
reached, your devices stop looking up sites instead of quietly going back to
your internet provider. Turn the server on (or wake it up) and wait a
minute. To get one device back online right away, turn off the DNS provider
in its FIPS app.

If the computer is on but the problem continues, open a terminal on it
and run:

```bash
cd ~/fips-dns && docker compose up -d
```

Then wait about a minute and run the health check. It says what's down and
how to fix it. Right after a start it shows red until each part passes its
first check; give it another minute and run it again.

```bash
bash ~/fips-dns/scripts/healthcheck.sh
```

`bash ~/fips-dns/scripts/dns-check.sh` asks Pi-hole for a name and an ad
domain and says plainly whether it answers.

**"Docker isn't installed"** or **"Docker is installed but not
running."** On Linux, run `bash install.sh` again and answer Y when it
offers to install Docker. Otherwise install or open Docker Desktop, wait
until it says it's running, then run `bash install.sh` again.

**A port is already in use by another program on this computer.** Another
app on the server is using the same port (8080 for the dashboard, 8053 for
Pi-hole, 21210 for FIPS). Close it and run `bash install.sh` again. If you
can't close it, change the matching line in the `fips-dns/.env` file
(`PIHOLE_ADMIN_PORT`, `FIPS_UDP_PORT`) to a free number and run the
installer again. If you change `FIPS_UDP_PORT`, use the new port in each
device's app.

**Linux: "permission denied" from a `docker` command.** Type `sudo` and a
space in front of the command, then enter your password.

**Running the installer again is safe.** It refreshes the server's setup
files and keeps your password, settings, key and allowed devices.

For the technical details behind each part, see
[Gotchas & Troubleshooting](gotchas.md) and the layer pages in the sidebar.
