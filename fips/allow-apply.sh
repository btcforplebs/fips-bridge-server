#!/bin/sh
# fips-dns allow-apply: make the firewall follow the allow list.
#
# The allow list (cfg/allow.list) is the only source. One device per line:
#
#   <npub> <name...>      a device by its FIPS key (what `fips-dns allow` writes)
#   <fd address> <name>   a device by its mesh address, for one whose npub you
#                         don't have (it must be the exact /128 it uses)
#
# Blank lines and lines starting with # are ignored. A line that doesn't read
# is logged and skipped; the rest still apply.
#
# Each npub becomes its mesh address through `fipsctl address`, which derives
# it exactly as the daemon does and checks the key's checksum, so this script
# never does crypto. Then one of two backends lets exactly those addresses
# reach port 53 on the mesh interface:
#
#   nft  writes the drop-in that upstream's fips.nft includes
#        (/etc/fips/fips.d/dns-allow.nft). The netns container reloads the
#        table when it changes, after `nft -c` accepts it; with
#        FIPS_DNS_NFT_MAIN set, this script loads it itself the same way.
#   ufw  adds `allow in on fips0 ... port 53` rules for the listed addresses
#        and deletes the ones that are no longer listed. It only ever touches
#        rules whose comment starts with "fips-dns allow". Used on a host whose
#        node is a native fips.service and whose firewall is ufw (a droplet).
#        It refuses to run unless ufw is active and drops incoming by default,
#        so a missing rule means no DNS, never open DNS.
#
# The Tor switch (cfg/tor/switch) is the one other thing it reads, nft only:
# while it says "on", the same addresses may also reach port 9051, Tor's
# .onion-only port. The ufw backend never opens it: a host-mode server has no
# Tor container.
#
# A list file that does not exist changes nothing (the firewall stays as it
# is). An empty list allows nobody.
#
#   allow-apply.sh --once        apply now if the list changed, exit
#   allow-apply.sh --once --force  apply now whatever changed
#   allow-apply.sh --watch       apply every time the list changes (2 s poll)
#   allow-apply.sh --resolve     print address<TAB>name<TAB>npub-or-address
#   allow-apply.sh --applied     print the addresses the firewall lets in now
#   allow-apply.sh --address <npub>  print one key's mesh address
#   allow-apply.sh --clean-name <text>  print a name as it would be stored
#
# Environment (defaults suit the netns container):
#   FIPS_DNS_ALLOW_LIST  /etc/fips-dns/allow.list
#   FIPS_DNS_TOR_SWITCH  tor/switch next to the allow list
#   FIPS_DNS_BACKEND     nft or ufw; default ufw when ufw is active, else nft
#   FIPS_DNS_NFT_DROPIN  /etc/fips/fips.d/dns-allow.nft
#   FIPS_DNS_NFT_MAIN    unset (the netns loop reloads); set to load it here
#   FIPS_DNS_IFACE       fips0
#   FIPS_DNS_FIPSCTL     fipsctl
#   FIPS_DNS_STATE_DIR   /run/fips-dns
set -u

LIST=${FIPS_DNS_ALLOW_LIST:-/etc/fips-dns/allow.list}
TOR_SWITCH=${FIPS_DNS_TOR_SWITCH:-$(dirname "$LIST")/tor/switch}
DROPIN=${FIPS_DNS_NFT_DROPIN:-/etc/fips/fips.d/dns-allow.nft}
NFT_MAIN=${FIPS_DNS_NFT_MAIN:-}
IFACE=${FIPS_DNS_IFACE:-fips0}
FIPSCTL=${FIPS_DNS_FIPSCTL:-fipsctl}
STATE=${FIPS_DNS_STATE_DIR:-/run/fips-dns}
TAG="fips-dns allow"

now() { date -u +%FT%TZ; }
log() { echo "$(now) allow-apply: $*" >&2; }

# A name only ever lands in a # comment (nft) or a ufw comment. Keep printable
# ASCII, drop quotes, backquote, backslash, ; and $, squeeze spaces, cut to 64.
clean_name() {
  printf '%s' "$*" | LC_ALL=C tr -cd ' -~' | LC_ALL=C tr -d '\042\047\073\134\140\044' |
    LC_ALL=C tr -s ' ' | sed 's/^ //; s/ $//' | LC_ALL=C cut -c1-64
}

is_npub() { printf '%s' "$1" | grep -Eqx 'npub1[02-9ac-hj-np-z]{58}'; }
# A mesh address: fd00::/8, hex and colons only, nothing that could end a rule.
is_addr() { printf '%s' "$1" | grep -Eqx 'fd[0-9a-f]{0,2}(:[0-9a-f]{0,4}){1,7}' && [ ${#1} -le 39 ]; }

# One npub to its mesh address, or fail.
address_of() {
  is_npub "$1" || return 1
  # fipsctl also checks the key is a secp256k1 point, as the daemon does.
  # stdin is /dev/null: resolve() reads the list on its stdin.
  a=$($FIPSCTL address "$1" </dev/null 2>/dev/null | tr -d ' \r\n' | tr 'A-F' 'a-f') || return 1
  is_addr "$a" || return 1
  printf '%s\n' "$a"
}

# The list as address<TAB>name<TAB>id, one per device, duplicates dropped.
resolve() {
  [ -f "$LIST" ] || return 0
  seen=" "
  n=0
  while IFS= read -r line || [ -n "$line" ]; do
    n=$((n + 1))
    line=$(printf '%s' "$line" | tr '\t\r' '  ')
    set -f
    # shellcheck disable=SC2086
    set -- $line
    set +f
    [ $# -eq 0 ] && continue
    case $1 in \#*) continue ;; esac
    id=$(printf '%s' "$1" | tr 'A-Z' 'a-z')
    shift
    name=$(clean_name "$*")
    case $id in
      npub1*)
        if ! addr=$(address_of "$id"); then
          log "allow.list line $n skipped: not a valid npub"
          continue
        fi ;;
      fd*)
        addr=$id
        if ! is_addr "$addr"; then
          log "allow.list line $n skipped: not a mesh address (fd00::/8)"
          continue
        fi ;;
      *)
        log "allow.list line $n skipped: starts with neither npub1 nor fd"
        continue ;;
    esac
    case $seen in *" $addr "*) log "allow.list line $n skipped: already listed above"; continue ;; esac
    seen="$seen$addr "
    printf '%s\t%s\t%s\n' "$addr" "$name" "$id"
  done < "$LIST"
}

# ---- nft backend ----------------------------------------------------------

tor_on() { [ "$(head -c 16 "$TOR_SWITCH" 2>/dev/null | tr -d ' \t\r\n')" = on ]; }

render_nft() { # resolved list on stdin
  tor=0; tor_on && tor=1
  awk -F'\t' -v ifc="$IFACE" -v tor="$tor" '
    BEGIN {
      print "# GENERATED by fips-dns (fips/allow-apply.sh) from cfg/allow.list. Do not"
      print "# edit: change the allow list (fips-dns allow/remove, or the dashboard)."
      print "# Mesh nodes listed here may ask for DNS (port 53)" (tor ? " and use Tor (port 9051)" : " only") ". One /128 per"
      print "# device; address = fd + first 15 bytes of sha256(x-only pubkey)."
    }
    { printf "#   %s  %s\n", $1, ($2 == "" ? "(no name)" : $2); addrs = addrs (addrs == "" ? "" : ", ") $1 }
    END {
      if (addrs == "") {
        print "# No devices are allowed, so fips.nft'"'"'s default-deny drops all DNS"
        print "# from the mesh."
        exit
      }
      print "# Everything else on " ifc " is dropped by fips.nft'"'"'s default-deny."
      print "define fips_dns_clients = { " addrs " }"
      print "ip6 saddr $fips_dns_clients udp dport 53 accept"
      print "ip6 saddr $fips_dns_clients tcp dport 53 accept"
      if (tor) {
        print "# Tor is on: the same devices may open .onion sites."
        print "ip6 saddr $fips_dns_clients tcp dport 9051 accept"
      }
    }'
}

apply_nft() {
  want="$STATE/want.nft"
  resolve | render_nft > "$want" || return 1
  if [ -f "$DROPIN" ] && cmp -s "$want" "$DROPIN"; then
    return 0
  fi
  mkdir -p "$(dirname "$DROPIN")"
  tmp="$(dirname "$DROPIN")/.dns-allow.nft.tmp.$$"
  cp "$want" "$tmp" && chmod 0644 "$tmp" && mv -f "$tmp" "$DROPIN" || { rm -f "$tmp"; return 1; }
  log "wrote $DROPIN ($(grep -c '^#   ' "$DROPIN") device(s))"
  if [ -n "$NFT_MAIN" ]; then
    if nft -c -f "$NFT_MAIN" && nft -f "$NFT_MAIN"; then
      log "firewall table reloaded"
    else
      log "the new allow list did not load; the firewall table is unchanged"
      return 1
    fi
  fi
}

applied_nft() {
  if out=$(nft list table inet fips 2>/dev/null); then
    printf '%s\n' "$out" | grep -o 'fd[0-9a-f:]*' | sort -u
  elif [ -f "$DROPIN" ]; then
    sed -n 's/^define fips_dns_clients = { \(.*\) }$/\1/p' "$DROPIN" | tr ',' '\n' | tr -d ' ' | grep . | sort -u
  fi
}

# ---- ufw backend ----------------------------------------------------------

ufw_guard() {
  out=$(ufw status verbose 2>&1) || { log "ufw status failed: $out"; return 1; }
  printf '%s\n' "$out" | grep -q '^Status: active' ||
    { log "ufw is not active, so nothing would drop DNS from strangers; not applying"; return 1; }
  printf '%s\n' "$out" | grep -q '^Default: deny (incoming)' ||
    { log "ufw does not drop incoming by default; not applying"; return 1; }
}

# The managed rules as "proto address", from `ufw status`.
ufw_current() {
  ufw status 2>/dev/null | awk -v ifc="$IFACE" '
    ($1 == "53/udp" || $1 == "53/tcp") && $2 == "on" && $3 == ifc && $4 == "ALLOW" &&
    $6 == "#" && $7 == "fips-dns" && $8 == "allow" { split($1, p, "/"); print p[2], $5 }' | sort -u
}

apply_ufw() {
  ufw_guard || return 1
  want="$STATE/want.ufw"
  resolve > "$STATE/resolved" || return 1
  awk -F'\t' '{ print "udp", $1; print "tcp", $1 }' "$STATE/resolved" | sort -u > "$want"
  ufw_current > "$STATE/have.ufw"
  rc=0
  # Add first, then delete, so a device that stays listed never loses DNS.
  comm -23 "$want" "$STATE/have.ufw" | while read -r proto addr; do
    name=$(awk -F'\t' -v a="$addr" '$1 == a { print $2; exit }' "$STATE/resolved")
    if ufw allow in on "$IFACE" proto "$proto" from "$addr" to any port 53 comment "$TAG${name:+ $name}" >/dev/null; then
      log "allowed $addr ($proto)${name:+ $name}"
    else
      log "ufw refused to add $addr ($proto)"
    fi
  done
  comm -13 "$want" "$STATE/have.ufw" | while read -r proto addr; do
    if ufw delete allow in on "$IFACE" proto "$proto" from "$addr" to any port 53 >/dev/null; then
      log "removed $addr ($proto)"
    else
      log "ufw refused to delete $addr ($proto)"
    fi
  done
  ufw_current > "$STATE/have.ufw"
  if ! cmp -s "$want" "$STATE/have.ufw"; then
    log "ufw rules still differ from the allow list"
    rc=1
  fi
  return $rc
}

applied_ufw() { ufw_current | awk '{ print $2 }' | sort -u; }

# ---- driver ---------------------------------------------------------------

pick_backend() {
  case ${FIPS_DNS_BACKEND:-} in
    nft|ufw) echo "$FIPS_DNS_BACKEND" ;;
    "") if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then echo ufw; else echo nft; fi ;;
    *) log "FIPS_DNS_BACKEND must be nft or ufw, not '$FIPS_DNS_BACKEND'"; return 1 ;;
  esac
}

list_hash() { { echo "$BACKEND"; tor_on && echo tor; cat "$LIST" 2>/dev/null; } | cksum; }

# Applies when the list changed since the last good apply, or when forced.
apply() { # $1 = force (1/0)
  if [ ! -f "$LIST" ]; then
    return 0
  fi
  h=$(list_hash)
  if [ "$1" = 0 ] && [ "$h" = "$(cat "$STATE/applied.hash" 2>/dev/null)" ]; then
    # nft: also catch a drop-in changed behind our back.
    if [ "$BACKEND" = ufw ] || { [ -f "$DROPIN" ] && cmp -s "$STATE/want.nft" "$DROPIN"; }; then
      return 0
    fi
  fi
  if "apply_$BACKEND"; then
    echo "$h" > "$STATE/applied.hash"
  else
    rm -f "$STATE/applied.hash"
    return 1
  fi
}

cmd=${1:-}
case $cmd in
  --clean-name) shift; clean_name "$*"; echo; exit 0 ;;
  --address) shift; address_of "${1:-}" || { echo "not a valid npub: ${1:-}" >&2; exit 1; }; exit 0 ;;
  --resolve) resolve; exit 0 ;;
esac
mkdir -p "$STATE" 2>/dev/null || { log "can't create $STATE"; exit 1; }
BACKEND=$(pick_backend) || exit 2
export BACKEND
case $cmd in
  --applied) "applied_$BACKEND"; exit 0 ;;
  --once)
    force=0; [ "${2:-}" = --force ] && force=1
    # Run the body under the lock by re-entering with a private flag.
    if [ -z "${FIPS_DNS_LOCKED:-}" ] && command -v flock >/dev/null 2>&1; then
      FIPS_DNS_LOCKED=1 exec flock "$STATE/lock" "$0" "$@"
    fi
    apply "$force"; exit $? ;;
  --watch)
    log "watching $LIST ($BACKEND backend)"
    tick=0
    while :; do
      # ufw: a full check every minute too, to repair rules edited by hand.
      force=0
      [ "$BACKEND" = ufw ] && [ $((tick % 30)) -eq 0 ] && force=1
      if [ $force = 1 ]; then "$0" --once --force; else "$0" --once; fi || true
      tick=$((tick + 1))
      sleep 2
    done ;;
  *) sed -n '/^#   allow-apply.sh --once /,/^#   allow-apply.sh --clean-name/p' "$0" | sed 's/^#   //' >&2; exit 2 ;;
esac
