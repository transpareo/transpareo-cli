package signer

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"testing"
)

// vectors is testdata/platform_vectors.json: a request signed in
// the cluster's canonical form with the platform's request key,
// and an Ed25519 and a P-256 private key of the kind the signer
// refuses to load.
type vectors struct {
	Ed25519PrivatePEM  string `json:"ed25519_private_pem"`
	P256PrivatePEM     string `json:"p256_private_pem"`
	PlatformPrivatePEM string `json:"platform_private_pem"`
	PlatformPublicPEM  string `json:"platform_public_pem"`
	SignedRequest      struct {
		Method, Host, Path, Timestamp, Nonce, Body, Signature string
	} `json:"signed_request"`
}

func loadVectors(t *testing.T) *vectors {
	t.Helper()
	data, err := os.ReadFile("testdata/platform_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func (v *vectors) platformKey(t *testing.T) ed25519.PublicKey {
	t.Helper()
	key, err := ParseEd25519PublicKey([]byte(v.PlatformPublicPEM))
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// key answers the test-only P-384 key of the platform's vectors.
func (v *p384Vectors) key(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ParsePrivateKey([]byte(v.PrivatePEM))
	if err != nil {
		t.Fatal(err)
	}
	return key.(*ecdsa.PrivateKey)
}

func (v *p384Vectors) signer(t *testing.T) *Signer {
	t.Helper()
	s, err := New(v.key(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}
