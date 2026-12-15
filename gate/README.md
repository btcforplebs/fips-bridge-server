# gate: Nostr login for the admin pages

The hub and Pi-hole's admin page stay on loopback. The gate listens on one
home-network address and lets a browser through only after the owner's Nostr
key signs a one-time challenge (NIP-98, kind 27235).

- **Sign in:** a NIP-07 browser extension (one click), or any other signer
  (NIP-46 bunker, Amber, `nak`): open "Use another signer", run the `nak`
  command it shows (`--sec bunker://…` works), paste the signed event.
- **The proof:** the event's `u` tag is the challenge URL (with a fresh
  random nonce), `method` is `POST`, `created_at` within 60 s, nonce unused
  and under 2 minutes old, burned on first try, right or wrong. BIP-340
  signature checked, and the key must be `GATE_OWNER`. Ten refused logins
  from one address lock it out for five minutes. One address holds at most
  four live challenges, so a flood cannot evict anyone else's.
- **After:** a random session cookie, `HttpOnly`, `SameSite=Strict`, 30
  minutes by default (`GATE_SESSION`), in memory only, and good only from
  the address that logged in. Cookies ignore the port, so pages on other
  ports of the same box are "same-site": the gate refuses any request whose
  `Sec-Fetch-Site` is not `same-origin`/`none` or whose `Origin` is not its
  own, before proxying. `X-Real-IP`/`Forwarded` from clients are dropped. `/admin/` and `/api/`
  (but not the hub's `/api/status`) go to Pi-hole, which still asks for its own
  password; everything else goes to the hub.
- **Never on the mesh:** `GATE_LISTEN` must name one address (0.0.0.0 and ::
  are refused), the nft table `inet fips_dns_gate` drops the port on every
  interface but the LAN one (and lo), fips0 by name too. Foreign `Host`
  headers (DNS rebinding) get 421, non-private clients 403.

Standard library only, like the hub. `go test ./...` signs with throwaway keys
only, including one event signed by `nak`, and checks a wrong key is refused.

Install on the server (`scripts/install-gate.sh` has the details):

```sh
(cd gate && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o fips-dns-gate .)
sudo bash scripts/install-gate.sh gate/fips-dns-gate 192.168.4.82:8088 npub1…
sudo bash scripts/install-gate.sh --uninstall   # rollback
```
