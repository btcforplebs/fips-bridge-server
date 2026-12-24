#!/usr/bin/env bash
# Tests the allow list end to end with the real firewalls: fips/allow-apply.sh
# (both backends) and the fips-dns CLI.
#
#   sudo bash scripts/test-allow.sh
#
# Linux only, as root (CI runs it with sudo; on a Mac run it in a throwaway
# privileged container). Needs nft, ufw, ip and python3. Everything happens
# inside two network namespaces it makes and deletes, so the host's own
# firewall is not touched, except that ufw keeps its rule files in /etc/ufw:
# they are backed up first and put back at the end.
#
# `fipsctl address` is a stand-in here (python, same derivation: fd + first
# 15 bytes of sha256 of the x-only key, bech32 checksum checked).
#
# What it proves:
#   - the list reads: npubs, address lines, comments, bad keys skipped,
#     duplicates dropped, names cleaned of anything that could end a rule
#   - nft: the drop-in renders, loads into a real table, an empty list
#     allows nobody, a missing list changes nothing
#   - ufw: a listed device's DNS packet is answered, a stranger's is dropped,
#     unmanaged rules are never touched, ufw off = refuse (fail closed)
#   - fips-dns allow / list / remove change what the firewall lets in
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT=$PWD

[[ $(uname -s) == Linux ]] || { echo "test-allow: Linux only"; exit 2; }
[[ $(id -u) == 0 ]] || { echo "test-allow: run as root (sudo)"; exit 2; }
for t in nft ufw ip python3; do command -v $t >/dev/null || { echo "test-allow: needs $t"; exit 2; }; done

tmp=$(mktemp -d)
SRV=fdtest-srv-$$
CLI=fdtest-cli-$$
ufw_backup=$tmp/ufw-etc
cp -a /etc/ufw "$ufw_backup"
cleanup() {
  ip netns pids "$SRV" 2>/dev/null | xargs -r kill 2>/dev/null || true
  ip netns del "$SRV" 2>/dev/null || true
  ip netns del "$CLI" 2>/dev/null || true
  rm -rf /etc/ufw && cp -a "$ufw_backup" /etc/ufw
  rm -rf "$tmp"
}
trap cleanup EXIT

fails=0
ok() { echo "ok   $*"; }
bad() { echo "FAIL $*"; fails=$((fails + 1)); }
check() { local what=$1; shift; if "$@"; then ok "$what"; else bad "$what"; fi; }

# ---- stand-in fipsctl ----
mkdir -p "$tmp/bin"
cp scripts/lib/test-fipsctl.py "$tmp/bin/fipsctl"
chmod +x "$tmp/bin/fipsctl"
export PATH="$tmp/bin:$PATH"
npub() { fipsctl npub-of "$1"; }
addr() { fipsctl address "$1"; }

A=$(npub phone-a); B=$(npub phone-b); S=$(npub stranger)
AA=$(addr "$A"); BA=$(addr "$B"); SA=$(addr "$S")
BROKEN=${A%?}q; [[ $BROKEN != "$A" ]] || BROKEN=${A%?}p
OFFCURVE=$(fipsctl npub-raw 0000000000000000000000000000000000000000000000000000000000000005)

export FIPS_DNS_STATE_DIR=$tmp/state FIPS_DNS_FIPSCTL=fipsctl
APPLY=$ROOT/fips/allow-apply.sh

echo "== the list reads"
cat > "$tmp/allow.list" <<EOF
# a comment

$A   Phone   A
$BROKEN broken key
${A^^} same key again, upper case
$BA	B by address
nonsense line
$S Sam"; flush ruleset; \$(reboot) \`id\` 'x'
EOF
out=$(FIPS_DNS_ALLOW_LIST=$tmp/allow.list "$APPLY" --resolve 2>"$tmp/err")
want=$(printf '%s\tPhone A\t%s\n%s\tB by address\t%s\n%s\tSam flush ruleset (reboot) id x\t%s' "$AA" "$A" "$BA" "$BA" "$SA" "$S")
check "resolve: npub, address line, cleaned name; bad lines skipped" [ "$out" = "$want" ]
check "resolve: says which lines it skipped" grep -q "line 4 skipped: not a valid npub" "$tmp/err"
check "resolve: duplicate dropped" grep -q "line 5 skipped: already listed above" "$tmp/err"
check "resolve: junk line skipped" grep -q "line 7 skipped" "$tmp/err"
long=$("$APPLY" --clean-name "$(printf 'x%.0s' {1..100})")
check "names cut to 64 characters" [ ${#long} -eq 64 ]
check "--address refuses a broken key" bash -c "! '$APPLY' --address '$BROKEN' 2>/dev/null"
check "--address refuses a key that is not a curve point" bash -c "! '$APPLY' --address '$OFFCURVE' 2>/dev/null"
check "--address refuses a hosts-file name" bash -c "! '$APPLY' --address localhost 2>/dev/null"

echo "== nft backend"
ip netns add "$SRV"
in_srv() { ip netns exec "$SRV" "$@"; }
mkdir -p "$tmp/fips.d"
cat > "$tmp/fips.nft" <<EOF
table inet fips
delete table inet fips
table inet fips {
  chain input {
    type filter hook input priority 0; policy accept;
    iifname != "fips0" accept
    include "$tmp/fips.d/*.nft"
    drop
  }
}
EOF
nftenv=(env FIPS_DNS_BACKEND=nft FIPS_DNS_ALLOW_LIST="$tmp/allow.list" FIPS_DNS_NFT_DROPIN="$tmp/fips.d/dns-allow.nft" FIPS_DNS_NFT_MAIN="$tmp/fips.nft")
check "nft: applies" in_srv "${nftenv[@]}" "$APPLY" --once 2>/dev/null
check "nft: drop-in lists the 3 addresses" grep -qx "define fips_dns_clients = { $AA, $BA, $SA }" "$tmp/fips.d/dns-allow.nft"
check "nft: the cleaned name never reaches a rule line" bash -c "! grep -v '^#' '$tmp/fips.d/dns-allow.nft' | grep -q reboot"
got=$(in_srv "${nftenv[@]}" "$APPLY" --applied | tr '\n' ' ')
check "nft: --applied reads the live table" [ "$got" = "$(printf '%s\n' "$AA" "$BA" "$SA" | sort | tr '\n' ' ')" ]
check "nft: Tor off = no rule for its port" bash -c "! grep -q 9051 '$tmp/fips.d/dns-allow.nft'"
mkdir -p "$tmp/tor"; echo on > "$tmp/tor/switch"
check "nft: Tor on applies, with the list unchanged" in_srv "${nftenv[@]}" "$APPLY" --once 2>/dev/null
check "nft: Tor on opens 9051 for the listed devices only" bash -c "ip netns exec $SRV nft list table inet fips | grep 9051 | grep -q 'ip6 saddr {.*accept' && [ \$(ip netns exec $SRV nft list table inet fips | grep -c 9051) = 1 ]"
echo off > "$tmp/tor/switch"
check "nft: Tor off applies" in_srv "${nftenv[@]}" "$APPLY" --once 2>/dev/null
check "nft: Tor off closes it again" bash -c "! ip netns exec $SRV nft list table inet fips | grep -q 9051"
printf '# nobody\n' > "$tmp/allow.list"
check "nft: empty list applies" in_srv "${nftenv[@]}" "$APPLY" --once 2>/dev/null
check "nft: empty list = no define, nobody allowed" bash -c "! grep -q define '$tmp/fips.d/dns-allow.nft' && [ -z \"\$(ip netns exec $SRV ${nftenv[*]} $APPLY --applied)\" ]"
cp "$tmp/fips.d/dns-allow.nft" "$tmp/before"
rm "$tmp/allow.list"
in_srv "${nftenv[@]}" "$APPLY" --once --force 2>/dev/null
check "nft: a missing list changes nothing" cmp -s "$tmp/before" "$tmp/fips.d/dns-allow.nft"
in_srv nft delete table inet fips

echo "== ufw backend, with real packets"
ip netns add "$CLI"
in_cli() { ip netns exec "$CLI" "$@"; }
ip link add fips0 netns "$SRV" type veth peer name c0 netns "$CLI"
in_srv ip link set lo up; in_cli ip link set lo up
in_srv ip link set fips0 up; in_cli ip link set c0 up
SRVA=fd99::53
in_srv ip -6 addr add "$SRVA/128" dev fips0 nodad
in_srv ip -6 route add fd00::/8 dev fips0
for a in "$AA" "$BA" "$SA"; do in_cli ip -6 addr add "$a/128" dev c0 nodad; done
in_cli ip -6 route add "$SRVA/128" dev c0
cat > "$tmp/dns.py" <<'PY'
import socket
s = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM); s.bind(("::", 53))
while True:
    d, a = s.recvfrom(512); s.sendto(b"answer:" + d, a)
PY
in_srv python3 "$tmp/dns.py" &
cat > "$tmp/ask.py" <<'PY'
import socket, sys
s = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM); s.bind((sys.argv[1], 0)); s.settimeout(1.5)
try:
    s.sendto(b"q", (sys.argv[2], 53)); s.recvfrom(512); print("answered")
except socket.timeout:
    print("dropped")
PY
ask() { in_cli python3 "$tmp/ask.py" "$1" "$SRVA"; }
sleep 0.5
check "ufw off: everyone is answered (the test's own baseline)" [ "$(ask "$SA")" = answered ]

ufwenv=(env FIPS_DNS_BACKEND=ufw FIPS_DNS_ALLOW_LIST="$tmp/allow.list")
printf '%s Phone A\n' "$A" > "$tmp/allow.list"
check "ufw inactive: refuses to apply (fail closed)" bash -c "! ip netns exec $SRV ${ufwenv[*]} $APPLY --once 2>$tmp/err"
check "ufw inactive: says why, adds no rule" bash -c "grep -q 'ufw is not active' $tmp/err && ! ip netns exec $SRV ufw show added | grep -q 'port 53'"
in_srv ufw --force reset >/dev/null
in_srv ufw default deny incoming >/dev/null
in_srv ufw allow in on fips0 to any port 22 proto tcp comment 'not ours' >/dev/null
in_srv ufw --force enable >/dev/null
# A rule left from a hand-made setup: same comment, so it is adopted, and as
# it is not on the list it goes.
in_srv ufw allow in on fips0 proto udp from "$BA" to any port 53 comment 'fips-dns allow' >/dev/null
check "ufw: applies" in_srv "${ufwenv[@]}" "$APPLY" --once
check "ufw: listed device answered" [ "$(ask "$AA")" = answered ]
check "ufw: stranger dropped" [ "$(ask "$SA")" = dropped ]
check "ufw: a managed rule not on the list was removed" [ "$(ask "$BA")" = dropped ]
check "ufw: the unmanaged rule is kept" bash -c "ip netns exec $SRV ufw status | grep -q 'not ours'"
check "ufw: comment carries the name" bash -c "ip netns exec $SRV ufw status | grep -q '# fips-dns allow Phone A'"
check "ufw: applying again changes nothing" bash -c "[ \"\$(ip netns exec $SRV ${ufwenv[*]} $APPLY --once --force 2>&1)\" = '' ]"

echo "== fips-dns CLI (host mode)"
stack=$tmp/stack
mkdir -p "$stack/cfg" "$stack/fips"
cp "$ROOT/fips-dns" "$stack/"; cp "$APPLY" "$stack/fips/"
echo "FIPS_DNS_MODE=host" > "$stack/.env"
ln -s "$stack/fips-dns" "$tmp/bin/fips-dns-link"
cli() { ip netns exec "$SRV" env FIPS_DNS_BACKEND=ufw "$tmp/bin/fips-dns-link" "$@"; }
check "cli: allow by npub (through a symlink, like /usr/local/bin)" cli allow "$S" "Sam's phone"
check "cli: allowed device answered" [ "$(ask "$SA")" = answered ]
check "cli: name stored clean" grep -qx "$S Sams phone" "$stack/cfg/allow.list"
check "cli: allow a fips: link takes its name" cli allow "fips:$B?name=Bob%20B&udp=1.2.3.4:2121"
check "cli: link's name stored" grep -qx "$B Bob B" "$stack/cfg/allow.list"
check "cli: allowing twice is fine" cli allow "$S"
check "cli: refuses a broken key" bash -c "! ip netns exec $SRV env FIPS_DNS_BACKEND=ufw $tmp/bin/fips-dns-link allow $BROKEN x 2>/dev/null"
check "cli: list shows both live" bash -c "ip netns exec $SRV env FIPS_DNS_BACKEND=ufw $tmp/bin/fips-dns-link list | grep -c '^yes ' | grep -qx 2"
check "cli: remove by name" cli remove "sams phone"
check "cli: removed device dropped" [ "$(ask "$SA")" = dropped ]
check "cli: the other one still answered" [ "$(ask "$BA")" = answered ]
check "cli: remove by npub" cli remove "$B"
check "cli: nobody left" [ "$(ask "$BA")" = dropped ]
check "cli: remove of an unknown device fails" bash -c "! ip netns exec $SRV $tmp/bin/fips-dns-link remove nobody 2>/dev/null"

echo
if [[ $fails -gt 0 ]]; then echo "test-allow: $fails failed"; exit 1; fi
echo "test-allow: all passed"
