package signer

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha512"
	"math/big"
	"testing"
)

// decompressP384 recovers the point behind a compressed encoding
// (0x02 or 0x03 and the x coordinate), as a verifier of the
// multikey does. y^2 = x^3 - 3x + b over the P-384 field.
func decompressP384(compressed []byte) (*big.Int, *big.Int) {
	if len(compressed) != 49 || (compressed[0] != 2 && compressed[0] != 3) {
		return nil, nil
	}
	params := elliptic.P384().Params()
	x := new(big.Int).SetBytes(compressed[1:])
	rhs := new(big.Int).Exp(x, big.NewInt(3), params.P)
	rhs.Sub(rhs, new(big.Int).Mul(x, big.NewInt(3)))
	rhs.Add(rhs, params.B)
	rhs.Mod(rhs, params.P)
	y := new(big.Int).ModSqrt(rhs, params.P)
	if y == nil {
		return nil, nil
	}
	if y.Bit(0) != uint(compressed[0]-2) {
		y.Sub(params.P, y)
	}
	return x, y
}

// publicKeyFromMultikey reads a 51-byte P-384 multikey: the
// prefix 0x81 0x24 and the compressed point.
func publicKeyFromMultikey(t *testing.T, multikey []byte) *ecdsa.PublicKey {
	t.Helper()
	if len(multikey) != 51 || multikey[0] != 0x81 || multikey[1] != 0x24 {
		t.Fatalf("multikey = %x", multikey)
	}
	x, y := decompressP384(multikey[2:])
	if x == nil {
		t.Fatal("the multikey does not decompress to a P-384 point")
	}
	uncompressed := append([]byte{0x04}, x.FillBytes(make([]byte, 48))...)
	uncompressed = append(uncompressed, y.FillBytes(make([]byte, 48))...)
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P384(), uncompressed)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// verifyES384 checks a raw signature of 96 bytes, r then s, over
// the SHA-384 of data.
func verifyES384(pub *ecdsa.PublicKey, data, sig []byte) bool {
	if len(sig) != 96 {
		return false
	}
	sum := sha512.Sum384(data)
	return ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:48]),
		new(big.Int).SetBytes(sig[48:]))
}
