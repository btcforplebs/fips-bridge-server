package main

// The login proof: a NIP-98 HTTP-auth event (kind 27235) signed by the
// owner's key over a one-time challenge.
//
// The gate hands out a challenge as a URL: http://<gate>/_gate/login?c=<nonce>.
// The signer signs an event whose "u" tag is exactly that URL and whose
// "method" tag is POST, and the browser POSTs it there in an
// "Authorization: Nostr <base64 event>" header. That binds one signature to
// one URL (so to one nonce), one method and one short window. Each nonce is
// removed the first time anyone presents it, right or wrong, so a captured
// event can never be played back, and an unused nonce dies after
// challengeTTL. On top of that the event must be fresh (created_at within
// eventSkew of now), the right kind, carry exactly one u and one method tag,
// have the id that its content hashes to, a valid BIP-340 signature, and come
// from the one owner key.

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	httpAuthKind  = 27235
	challengeTTL  = 2 * time.Minute
	eventSkew     = 60 * time.Second
	maxChallenges = 256
	// Live challenges one client address may hold. A real login asks once;
	// the cap stops one LAN machine from evicting everyone else's.
	maxChallengesPerIP = 4
	maxAuthHeader      = 8 << 10
)

type nostrEvent struct {
	ID        string     `json:"id"`
	PubKey    string     `json:"pubkey"`
	CreatedAt int64      `json:"created_at"`
	Kind      int        `json:"kind"`
	Tags      [][]string `json:"tags"`
	Content   string     `json:"content"`
	Sig       string     `json:"sig"`
}

// serialize is the NIP-01 form whose sha256 is the event id.
func (e *nostrEvent) serialize() []byte {
	var b bytes.Buffer
	b.WriteString(`[0,`)
	writeJSONString(&b, e.PubKey)
	b.WriteString(`,` + strconv.FormatInt(e.CreatedAt, 10) + `,` + strconv.Itoa(e.Kind) + `,[`)
	for i, t := range e.Tags {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('[')
		for j, s := range t {
			if j > 0 {
				b.WriteByte(',')
			}
			writeJSONString(&b, s)
		}
		b.WriteByte(']')
	}
	b.WriteString(`],`)
	writeJSONString(&b, e.Content)
	b.WriteByte(']')
	return b.Bytes()
}

// writeJSONString escapes exactly as NIP-01 says: \n \" \\ \r \t \b \f, every
// other byte as is. (encoding/json also escapes <, >, & and U+2028, which
// would give a different id.) Other control characters do not occur in a
// valid login event; the \u form below keeps the output valid JSON anyway.
func writeJSONString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\n':
			b.WriteString(`\n`)
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if c < 0x20 {
				fmt.Fprintf(b, `\u%04x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// checkSignature: the id is what the content hashes to, and the signature
// over that id is valid for the event's own pubkey.
func (e *nostrEvent) checkSignature() error {
	if !isHex(e.PubKey, 64) || !isHex(e.ID, 64) || !isHex(e.Sig, 128) {
		return errors.New("malformed id, pubkey or sig")
	}
	sum := sha256.Sum256(e.serialize())
	if hex.EncodeToString(sum[:]) != e.ID {
		return errors.New("id does not match the event")
	}
	pub, _ := hex.DecodeString(e.PubKey)
	sig, _ := hex.DecodeString(e.Sig)
	if !schnorrVerify(pub, sum[:], sig) {
		return errors.New("bad signature")
	}
	return nil
}

func (e *nostrEvent) onlyTag(name string) (string, error) {
	var v string
	n := 0
	for _, t := range e.Tags {
		if len(t) >= 1 && t[0] == name {
			n++
			if len(t) >= 2 {
				v = t[1]
			}
		}
	}
	if n != 1 {
		return "", fmt.Errorf("want exactly one %q tag, got %d", name, n)
	}
	return v, nil
}

// parseAuthHeader reads "Nostr <base64 JSON event>".
func parseAuthHeader(h string) (*nostrEvent, error) {
	if len(h) > maxAuthHeader {
		return nil, errors.New("authorization header too long")
	}
	scheme, b64, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Nostr") {
		return nil, errors.New("want Authorization: Nostr <base64 event>")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, errors.New("authorization is not base64")
	}
	var e nostrEvent
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return nil, errors.New("authorization is not a Nostr event")
	}
	return &e, nil
}

// challenges are the one-time nonces handed out and not yet presented.
type challenges struct {
	mu  sync.Mutex
	m   map[string]challenge // nonce -> who asked, and when it dies
	now func() time.Time
}

type challenge struct {
	exp  time.Time
	addr netip.Addr
}

func newChallenges(now func() time.Time) *challenges {
	return &challenges{m: map[string]challenge{}, now: now}
}

// oldest returns the live nonce closest to expiry, among those from addr
// (or among all, for an invalid addr).
func (c *challenges) oldest(addr netip.Addr) (string, int) {
	var key string
	var exp time.Time
	n := 0
	for k, v := range c.m {
		if addr.IsValid() && v.addr != addr {
			continue
		}
		n++
		if key == "" || v.exp.Before(exp) {
			key, exp = k, v.exp
		}
	}
	return key, n
}

func (c *challenges) issue(addr netip.Addr) string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	nonce := hex.EncodeToString(b[:])
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k, v := range c.m {
		if now.After(v.exp) {
			delete(c.m, k)
		}
	}
	// One address asking over and over only ever evicts its own nonces.
	for {
		k, n := c.oldest(addr)
		if n < maxChallengesPerIP {
			break
		}
		delete(c.m, k)
	}
	for len(c.m) >= maxChallenges {
		k, _ := c.oldest(netip.Addr{})
		delete(c.m, k)
	}
	c.m[nonce] = challenge{exp: now.Add(challengeTTL), addr: addr}
	return nonce
}

// take removes the nonce and says whether it was issued and still live. It
// is removed even when the caller goes on to reject the event.
func (c *challenges) take(nonce string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[nonce]
	delete(c.m, nonce)
	return ok && !c.now().After(v.exp)
}

// verifyLogin checks a login event against the URL it was POSTed to. The
// nonce has already been taken by the caller.
func verifyLogin(e *nostrEvent, wantURL, owner string, now time.Time) error {
	if e.Kind != httpAuthKind {
		return fmt.Errorf("kind %d, want %d", e.Kind, httpAuthKind)
	}
	skew := now.Sub(time.Unix(e.CreatedAt, 0))
	if skew > eventSkew || skew < -eventSkew {
		return fmt.Errorf("created_at is %s off this server's clock", skew.Round(time.Second))
	}
	u, err := e.onlyTag("u")
	if err != nil {
		return err
	}
	if u != wantURL {
		return fmt.Errorf("u tag %q is not this challenge", u)
	}
	m, err := e.onlyTag("method")
	if err != nil {
		return err
	}
	if m != "POST" {
		return fmt.Errorf("method tag %q, want POST", m)
	}
	if err := e.checkSignature(); err != nil {
		return err
	}
	if e.PubKey != owner {
		return errNotOwner
	}
	return nil
}

var errNotOwner = errors.New("this key is not allowed to log in")
