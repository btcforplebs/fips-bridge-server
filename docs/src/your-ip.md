# Your IP address: who sees what

This page is the honest version. FIPS Bridge Server moves your lookups away from
your internet provider, Google and Cloudflare. It does **not** make you
invisible, and it's not a VPN for your browsing. Here is who can see what.

"The server's IP" means your home IP if the server is at home, or the VPS's
IP if it runs on a rented server.

## What it hides

This section assumes a device whose lookups really go through the server:
its app has this server as its DNS provider. Check yours
([Quickstart, Step 7](quickstart.md#step-7-see-the-ads-disappear)).

- **Which websites your devices look up, from the network they're on.**
  A device's lookups travel to the server inside FIPS, encrypted. The network
  the device is on sees encrypted UDP traffic to the server's address, not
  the names of the sites.
- **Your lookups from Google, Cloudflare and other public DNS services.**
  The server doesn't use them. It finds every answer itself, starting from
  the internet's root servers.

## What it doesn't hide

- **The websites you visit still see your device's own IP address.** Only
  lookups go to the server. Your browsing goes straight from your device to
  the website, as it always did.
- **The network your device is on still sees which IP addresses you
  connect to**, and usually the site's name too, because most connections
  send it in the open when they start. Hiding that takes a full VPN, which
  this isn't.

## Who sees what

| Who | What they see | What they don't see |
|---|---|---|
| **Your device's network** (home Wi-Fi, café, mobile carrier) | That the device sends encrypted UDP traffic to the server's address, and the IP addresses it browses to | The names it looks up (they go to the server, encrypted) |
| **The server's internet provider** (your home ISP, or the VPS company's network) | The server's IP, and the names **the server** looks up, because it asks the internet's DNS servers in plain, unencrypted DNS. A repeat lookup is answered from the server's memory and not asked again. Away from home, also your devices' IPs as they connect in. | Which of your devices asked |
| **The VPS company** (VPS option only) | Everything on the machine, in principle, including the Pi-hole log of which device looked up what | Nothing is hidden from whoever controls the machine |
| **The internet's DNS servers** (root, `.com` and the like, and each site's own DNS server) | The server's IP and the name being looked up. The server only tells each one as much as it needs: a root server hears `com`, not the full name. | Which device asked, or your devices' IPs |
| **Other FIPS nodes** | The server doesn't link to any on its own; only your devices link to it. If a device's FIPS app also links to other nodes, that's the app's own setting. | Your lookups: they go over the device's direct, encrypted link to the server |
| **Your home Wi-Fi, with whole-house DNS on** (`dns-lan.sh`) | Lookups from devices on the Wi-Fi go to the server in plain, unencrypted DNS, so anyone who can watch your home network can read them. Lookups from devices using the FIPS app still travel encrypted. | |
| **Whoever runs the server** (you) | Every lookup from every allowed device, in the Pi-hole log. With Tor on, someone controlling the server could also see which `.onion` sites each device opens, and read pages that use plain `http://`. | |
| **The server's internet provider, with Tor on** | That the server uses Tor | Which `.onion` sites, or which device |

## Choices that change the picture

- **Run the server on a VPS** and the outside world sees the VPS's IP
  instead of your home's. The VPS company becomes the one who could see
  the server (see [Where to run it](where-to-run.md#on-a-vps)).
- **Forwarding UDP 21210 on your home router** lets your devices reach a home
  server while you're out. It also means anyone on the internet can reach
  that port. It's FIPS's encrypted listener, not an admin page, and only
  devices on the allow list get DNS answers through it.
- **Clear the Pi-hole log** or turn off its query logging in the Pi-hole
  settings if you'd rather not keep a history of lookups on the server.
