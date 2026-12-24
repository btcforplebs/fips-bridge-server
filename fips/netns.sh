#!/bin/sh
# The namespace owner. fips, Pi-hole and Unbound all join this container's
# network namespace, so it holds the firewall and outlives their restarts.
#
# 1. Load upstream's fips.nft (default-deny on fips0) plus the drop-ins in
#    /etc/fips/fips.d before fips0 ever exists. If the load fails, exit: the
#    joiners cannot start without this namespace, so DNS stays closed rather
#    than open.
# 2. Every 2 seconds, rewrite dns-allow.nft from the allow list
#    (/etc/fips-dns/allow.list, fips-dns-allow-apply) when the list changed,
#    and reload when a drop-in changed. A drop-in that does not parse is
#    refused and the loaded table stays as it was. No list file at all leaves
#    dns-allow.nft as it is.
# 3. After every load, rebuild a second small table that guards port 9051, Tor's
#    port (tor_guard).
set -u
export FIPS_DNS_BACKEND=nft
allow() { fips-dns-allow-apply --once || true; }
main=/usr/share/fips-dns/fips.nft
stamp() { cat /etc/fips/fips.d/*.nft /etc/fips/fips.d/forward/*.nft 2>/dev/null | sha256sum; }
now() { date -u +%FT%TZ; }

# Tor's port, 9051, and removed devices. fips.nft accepts packets of
# connections that are already open before it looks at the allow list, which is
# fine for DNS (each lookup is over in a moment) but would let a removed device
# keep its open .onion connections for as long as it liked. This table looks
# first: an open connection to 9051 from an address that isn't on the list any
# more is reset. New ones fall through to fips.nft, which drops them. It also
# drops 9051 from anywhere but the mesh. Every rule names tcp dport 9051, so it
# can never touch DNS: a rule without it here would also catch the answers
# Unbound gets over UDP. It only ever takes away, so if it can't load, say so
# and carry on: DNS must not depend on it.
tor_guard() {
  clients=$(sed -n 's/^define fips_dns_clients = \({ .* }\)$/\1/p' /etc/fips/fips.d/dns-allow.nft 2>/dev/null)
  for cut in 'reject with tcp reset' drop; do
    nft -f - <<NFT && return 0
add table inet fips_dns_tor
delete table inet fips_dns_tor
table inet fips_dns_tor {
  chain inbound {
    type filter hook input priority -10; policy accept;
    iifname != { "lo", "fips0" } tcp dport 9051 drop
    ${clients:+iifname "fips0" ip6 saddr $clients tcp dport 9051 return}
    iifname "fips0" tcp dport 9051 ct state established,related $cut
  }
}
NFT
  done
  echo "$(now) the guard for Tor's port did not load; a removed device keeps connections it already has open" >&2
}

allow
last=$(stamp)
nft -f "$main" || { echo "$(now) firewall table failed to load; not starting" >&2; exit 1; }
tor_guard
echo "$(now) TABLE_LOADED"
while sleep 2; do
  allow
  cur=$(stamp)
  [ "$cur" = "$last" ] && continue
  last=$cur
  if nft -c -f "$main" && nft -f "$main"; then
    tor_guard
    echo "$(now) TABLE_RELOADED (allow list changed)"
  else
    echo "$(now) allow list did not parse; the loaded table is unchanged" >&2
  fi
done
