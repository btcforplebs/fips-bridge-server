package main

// BIP-340 Schnorr signature verification over secp256k1, standard library
// only (math/big). This is the check behind every Nostr signature: the gate
// uses it to confirm that a login event was signed by the owner's key.
//
// Verification only touches public data (the event, the signature, the
// owner's public key), so constant time does not matter here. There is no
// signing in this binary; the tests carry their own signer.

import (
	"crypto/sha256"
	"math/big"
)

var (
	curveP, _  = new(big.Int).SetString("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEFFFFFC2F", 16)
	curveN, _  = new(big.Int).SetString("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141", 16)
	curveGx, _ = new(big.Int).SetString("79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798", 16)
	curveGy, _ = new(big.Int).SetString("483ADA7726A3C4655DA4FBFC0E1108A8FD17B448A68554199C47D08FFB10D4B8", 16)
	sqrtExp    = new(big.Int).Rsh(new(big.Int).Add(curveP, big.NewInt(1)), 2) // (p+1)/4
)

// point is an affine point; nil means the point at infinity.
type point struct{ x, y *big.Int }

func modP(v *big.Int) *big.Int { return v.Mod(v, curveP) }

func pointAdd(a, b *point) *point {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	var lam *big.Int
	if a.x.Cmp(b.x) == 0 {
		if a.y.Cmp(b.y) != 0 || a.y.Sign() == 0 {
			return nil // P + (-P)
		}
		// Doubling: lam = 3x^2 / 2y
		num := new(big.Int).Mul(a.x, a.x)
		num.Mul(num, big.NewInt(3))
		den := new(big.Int).Lsh(a.y, 1)
		den.ModInverse(modP(den), curveP)
		lam = modP(num.Mul(num, den))
	} else {
		num := modP(new(big.Int).Sub(b.y, a.y))
		den := modP(new(big.Int).Sub(b.x, a.x))
		den.ModInverse(den, curveP)
		lam = modP(num.Mul(num, den))
	}
	x := new(big.Int).Mul(lam, lam)
	x.Sub(x, a.x).Sub(x, b.x)
	modP(x)
	y := new(big.Int).Sub(a.x, x)
	y.Mul(y, lam).Sub(y, a.y)
	modP(y)
	return &point{x, y}
}

func pointMul(p *point, k *big.Int) *point {
	var r *point
	for i := k.BitLen() - 1; i >= 0; i-- {
		r = pointAdd(r, r)
		if k.Bit(i) == 1 {
			r = pointAdd(r, p)
		}
	}
	return r
}

var generator = &point{curveGx, curveGy}

// liftX returns the point with x coordinate x and an even y, or nil.
func liftX(xb []byte) *point {
	x := new(big.Int).SetBytes(xb)
	if x.Cmp(curveP) >= 0 {
		return nil
	}
	c := new(big.Int).Exp(x, big.NewInt(3), curveP)
	c.Add(c, big.NewInt(7))
	modP(c)
	y := new(big.Int).Exp(c, sqrtExp, curveP)
	if new(big.Int).Exp(y, big.NewInt(2), curveP).Cmp(c) != 0 {
		return nil
	}
	if y.Bit(0) == 1 {
		y.Sub(curveP, y)
	}
	return &point{x, y}
}

func taggedHash(tag string, parts ...[]byte) [32]byte {
	th := sha256.Sum256([]byte(tag))
	h := sha256.New()
	h.Write(th[:])
	h.Write(th[:])
	for _, p := range parts {
		h.Write(p)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// schnorrVerify is BIP-340 verification of sig (64 bytes) over msg by the
// x-only public key pub (32 bytes).
func schnorrVerify(pub, msg, sig []byte) bool {
	if len(pub) != 32 || len(sig) != 64 {
		return false
	}
	P := liftX(pub)
	if P == nil {
		return false
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	if r.Cmp(curveP) >= 0 || s.Cmp(curveN) >= 0 {
		return false
	}
	eh := taggedHash("BIP0340/challenge", sig[:32], pub, msg)
	e := new(big.Int).SetBytes(eh[:])
	e.Mod(e, curveN)
	sG := pointMul(generator, s)
	eP := pointMul(P, e)
	if eP != nil {
		eP = &point{eP.x, new(big.Int).Sub(curveP, eP.y)}
		if eP.y.Cmp(curveP) == 0 {
			eP.y.SetInt64(0)
		}
	}
	R := pointAdd(sG, eP)
	if R == nil || R.y.Bit(0) == 1 {
		return false
	}
	return R.x.Cmp(r) == 0
}
