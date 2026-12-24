# FIPS Bridge Server

The server half of the FIPS Bridge app: self-hosted, ad-filtered, DNSSEC-validated DNS for **your devices on the
FIPS mesh**: one installer, one allow list, no third-party
control plane. It can also open `.onion` sites for them with
[Tor](tor.md), off by default.

It used to be called FIPS DNS. The `fips-dns` folder, command, containers and
settings keep that name, so servers already running update as before.

## The problem this solves

Every time a device looks up a website, that lookup ("what's the address
for example.com?") normally goes to your ISP, or to Google/Cloudflare if
you've set a custom DNS. Whoever answers that lookup sees every site you
visit: a browsing history sitting with a third party.

FIPS Bridge Server answers those lookups yourself, on a computer you control (the
**DNS server**), and filters out ads and trackers on the way. Your devices
reach it over FIPS, an encrypted mesh where every device is known by its own
key, and the server only answers the devices on its allow list.

## How a lookup travels

```
your device (FIPS Bridge app) → FIPS (encrypted, UDP) → Pi-hole (filter) → Unbound (answer)
```

| Layer | Component | Role |
|---|---|---|
| 1 | **Unbound** | Recursive resolver: asks the internet's root servers directly, never Google/Cloudflare. Validates DNSSEC. |
| 2 | **Pi-hole** | Filtering and visibility. Blocks ad/tracker domains before they're looked up. Upstream = Unbound only. |
| 3 | **FIPS** | Transport and access control. The encrypted link from each device to the server, plus a default-deny firewall that lets only allowed devices ask for DNS. |
| 4 | **Dashboard and allow list** | The hub at `http://localhost:8080` and the terminal setup: this server's ID, how devices link, and which devices may use it. |

**"Fail closed":** if the server is down or out of reach, a device pointed at
it fails its lookups rather than silently falling back to whatever DNS is
around. You notice immediately instead of silently losing protection. Turning
off the DNS provider in that device's app restores its normal DNS
straight away.

New here? Start with [Before you install](before-you-install.md), then
[Where to run it](where-to-run.md). See [Quickstart](quickstart.md) to get
running, or read each layer's page for the technical detail behind it.
