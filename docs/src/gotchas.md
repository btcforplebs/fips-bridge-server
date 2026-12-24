# Gotchas & Troubleshooting

## A device was added but gets no answers

Check each piece in order:

1. **Is it on the allow list?** `bash scripts/allow.sh list` in the
   `fips-dns` folder, or the dashboard's device list. The ID must be the
   device's own `npub1…` from its FIPS app, not the server's.
2. **Is it linked?** In the device's FIPS app the server should show as a
   connected peer. If not, check the address and port (`21210`, UDP) and that
   the device can reach that address from where it is.
3. **Is the server the app's DNS provider?** It must be the server's npub (or,
   in an app that asks for an address, its `fd…` mesh address, port 53, not its
   home-network address).
4. **Does Pi-hole answer at all?** `bash scripts/dns-check.sh` asks it for a
   name and an ad domain and says plainly whether it answers.

## Away from home, nothing loads

The device's app is trying to reach the server at an address it can't get
to (often the home-network address, like `192.168.1.20`). Because DNS fails
closed, it can't look anything up. Either turn the DNS provider off while you're
out, or make the server reachable: run it on a VPS, or forward UDP 21210 on
your router to it and give the app an address that works from outside. This
path is built but not tested yet.

## Host port 53 conflicts

On many Linux hosts, `systemd-resolved` holds port 53. This stack doesn't
publish port 53 from the namespace at all: Pi-hole listens only on the mesh
interface (`fips0`) and the internal bridge, so there's normally nothing to
fix. The one exception is whole-house DNS (`dns-lan.sh on`), which publishes
port 53 on your home-network address, so nothing else on the server may
hold that port.

## Restarting the FIPS daemon

Safe. The daemon, Pi-hole and Unbound share a network namespace that a
separate holder container (`fips-dns-netns`) owns, so a daemon restart
never strands the other two. If the holder itself restarts, Pi-hole, Unbound
and the daemon each exit on their next healthcheck (about 15 seconds) and
come back inside the new namespace. Expect DNS to drop for up to a minute
while that happens. `bash scripts/healthcheck.sh` shows when it's back.

## Don't edit `dns-allow.nft` by hand

`cfg/fips/fips.d/dns-allow.nft` is written by the hub from `cfg/allow.list`
and replaced on every change. Edit the allow list instead, through the
dashboard or `scripts/allow.sh`. If you add your own `*.nft` file to
`cfg/fips/fips.d`, it's included too; the holder checks the whole rule set
(`nft -c`) before loading, and keeps the old rules if the check fails.

## An empty allow list blocks everyone

That's on purpose: the firewall is default-deny, and with no devices listed
no DNS query from the mesh gets through.

## Keep the server's key

`cfg/fips/fips.key` is the server's identity. If it's lost, the server gets a
new ID and mesh address on the next start, and every device has to be
pointed at the new ones. Updating with the installer keeps it; uninstalling
deletes it.

## Single point of failure

One server is one point of failure for the DNS of every device pointed at it
(by design, see "fail closed" in the [Introduction](README.md)). There's no
network-wide switch: if the server is down, each device's owner turns the
DNS provider off in their own FIPS app, or you restart the stack on the
server (`docker compose up -d`) and wait a minute.

## FIPS is pinned to a commit, not a release

The stack builds [jmcorgan/fips](https://github.com/jmcorgan/fips) at one
exact commit, v0.6.0 (`adff28a10`), so two installs never build different code. Every
container image is pinned by digest for the same reason, and
`scripts/check-pins.sh` fails if anything is unpinned or out of step.

## Docker Desktop and reboots

On a Mac or Windows server the stack only comes back after a reboot if
Docker Desktop starts with it. Turn that on in Docker Desktop's settings.

## Unbound logs "failed to get a delegation (eg. prime failure)"

Unbound looks every name up starting from the internet's root DNS servers.
That line means it could not reach them, so every lookup fails and the
installer's last step (or `bash scripts/dns-check.sh`) shows ❌. It has two
causes, and Unbound sorts them out by itself:

- **The network can't reach the root servers** right now: Docker's network
  still starting after an install or a reboot, an internet outage, or
  something blocking DNS (port 53) to the internet, such as a VPN or
  firewall app (Little Snitch, LuLu, a VPN client) or the router. Unbound
  waits up to about a minute for the root servers before it starts, then
  keeps serving names it already knows, and answers again by itself as soon
  as they're reachable. Restarting it wouldn't help, so it doesn't.
  `dns-check.sh` says which root server it tried and what came back. If it
  stays this way, the network is blocking DNS: turn the VPN or firewall app
  off, or allow Docker through it.
- **The root servers answer but Unbound still fails**: Unbound itself is
  stuck. Its health check (every 20 seconds) notices, clears Unbound's
  server and failure caches, and if that's not enough, restarts it (at most
  once every 5 minutes). `dns-check.sh` does the same on the spot. Nobody
  needs to type anything; `docker compose logs unbound` shows a
  `self-heal:` line saying what it did.

Docker itself never restarts a container marked "unhealthy". That's why
Unbound's health check does the restart.
