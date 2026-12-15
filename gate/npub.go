package main

// npub decoding (BIP-173 bech32), copied from hub/npub.go so the gate stays a
// single standard-library module. Only decoding is needed here.

import (
	"errors"
	"strings"
)

const npubHRP = "npub"

const bech32Charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

var (
	errNotNpub      = errors.New("that is not a device ID: it should start with npub1")
	errBadNpub      = errors.New("that device ID is not valid: check it was copied in full, with nothing missing or added")
	errBadNpubCheck = errors.New("that device ID has a typo in it (its checksum does not match): copy it again from the device")
)

func bech32Polymod(values []byte) uint32 {
	gen := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i := 0; i < 5; i++ {
			if (top>>uint(i))&1 == 1 {
				chk ^= gen[i]
			}
		}
	}
	return chk
}

func bech32HRPExpand(hrp string) []byte {
	out := make([]byte, 0, len(hrp)*2+1)
	for i := 0; i < len(hrp); i++ {
		out = append(out, hrp[i]>>5)
	}
	out = append(out, 0)
	for i := 0; i < len(hrp); i++ {
		out = append(out, hrp[i]&31)
	}
	return out
}

// convertBits regroups a bit stream, as BIP-173 does between 8-bit bytes and
// 5-bit bech32 characters. Decoding (pad false) rejects leftover bits that
// are not zero padding.
func convertBits(data []byte, from, to uint, pad bool) ([]byte, bool) {
	var acc, bits uint
	maxv := uint(1)<<to - 1
	var out []byte
	for _, v := range data {
		if uint(v)>>from != 0 {
			return nil, false
		}
		acc = acc<<from | uint(v)
		bits += from
		for bits >= to {
			bits -= to
			out = append(out, byte(acc>>bits&maxv))
		}
	}
	if pad {
		if bits > 0 {
			out = append(out, byte(acc<<(to-bits)&maxv))
		}
	} else if bits >= from || acc<<(to-bits)&maxv != 0 {
		return nil, false
	}
	return out, true
}

// decodeNpub checks an npub (human-readable part, characters, checksum,
// length) and returns the 32-byte key it carries.
func decodeNpub(s string) ([32]byte, error) {
	var key [32]byte
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "nostr:")
	if len(s) < 8 || len(s) > 90 {
		if !strings.HasPrefix(strings.ToLower(s), npubHRP+"1") {
			return key, errNotNpub
		}
		return key, errBadNpub
	}
	lower, upper := strings.ToLower(s), strings.ToUpper(s)
	if s != lower && s != upper {
		return key, errBadNpub
	}
	s = lower
	sep := strings.LastIndexByte(s, '1')
	if sep < 1 || s[:sep] != npubHRP {
		return key, errNotNpub
	}
	if len(s)-sep-1 < 6 {
		return key, errBadNpub
	}
	data := make([]byte, 0, len(s)-sep-1)
	for i := sep + 1; i < len(s); i++ {
		v := strings.IndexByte(bech32Charset, s[i])
		if v < 0 {
			return key, errBadNpub
		}
		data = append(data, byte(v))
	}
	if bech32Polymod(append(bech32HRPExpand(npubHRP), data...)) != 1 {
		return key, errBadNpubCheck
	}
	raw, ok := convertBits(data[:len(data)-6], 5, 8, false)
	if !ok || len(raw) != 32 {
		return key, errBadNpub
	}
	copy(key[:], raw)
	return key, nil
}
