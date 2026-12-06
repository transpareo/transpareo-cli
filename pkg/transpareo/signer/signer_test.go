package signer

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/transpareo/transpareo-cli/pkg/transpareo/signer/internal/base58"
)

// TestPlatformProofValuesVerify checks the proof values the
// platform's code made: 96 bytes of r and s behind "z", ES384
// over the hash data, under the key of the vectors.
func TestPlatformProofValuesVerify(t *testing.T) {
	v := loadP384Vectors(t)
	pub := &v.key(t).PublicKey
	for i, snap := range v.Documents.Snapshots {
		for j, proof := range snap.Proofs {
			sig := proofValueBytes(t, proof.ProofValue)
			if !verifyES384(pub, unbase64(t, proof.HashData), sig) {
				t.Errorf("snapshot %d, proof %d: the platform's proof value "+
					"(%d bytes) does not verify", i, j, len(sig))
			}
		}
	}
}

// TestDocumentsAnswerVerifiesOverThePlatformsHashData signs the
// request as posted and verifies every answer over the hash data
// the platform computed for it. No ECDSA signature repeats, so
// the values themselves differ from the platform's.
func TestDocumentsAnswerVerifiesOverThePlatformsHashData(t *testing.T) {
	v := loadP384Vectors(t)
	resp, err := v.signer(t).SignDocuments(v.documentsRequest(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Signatures) != len(v.Documents.Snapshots) {
		t.Fatalf("signatures = %+v", resp.Signatures)
	}
	pub := &v.key(t).PublicKey
	for i, want := range v.Documents.Snapshots {
		got := resp.Signatures[i]
		if got.Kind != want.Kind || len(got.ProofValues) != len(want.Proofs) {
			t.Fatalf("snapshot %d: %+v", i, got)
		}
		for j, value := range got.ProofValues {
			sig := proofValueBytes(t, value)
			if !verifyES384(pub, unbase64(t, want.Proofs[j].HashData), sig) {
				t.Errorf("snapshot %d, proof %d: the answer (%d bytes) does "+
					"not verify over the platform's hash data", i, j, len(sig))
			}
		}
	}
}

func TestDocumentsRefusals(t *testing.T) {
	s := loadP384Vectors(t).signer(t)
	if _, err := s.SignDocuments(&DocumentsRequest{}); err == nil {
		t.Error("no snapshots was accepted")
	}
	_, err := s.SignDocuments(&DocumentsRequest{Snapshots: []Snapshot{{
		Kind: "x", Body: "{}"}}})
	if err == nil || !strings.Contains(err.Error(), "proof configurations") {
		t.Errorf("err = %v", err)
	}
	_, err = s.SignDocuments(&DocumentsRequest{Snapshots: []Snapshot{{
		Kind: "x", Body: "{}", Proofs: []json.RawMessage{[]byte(`nope`)}}}})
	if err == nil {
		t.Error("a proof configuration that is not JSON was accepted")
	}
}

// TestDocumentsRefuseAnotherCryptosuite proves a proof
// configuration is signed only when it names the suite the key
// signs under: a proof naming another suite would verify nowhere.
func TestDocumentsRefuseAnotherCryptosuite(t *testing.T) {
	s := loadP384Vectors(t).signer(t)
	var eddsa DocumentsRequest
	body := loadVectors(t).SignedRequest.Body
	if err := json.Unmarshal([]byte(body), &eddsa); err != nil {
		t.Fatal(err)
	}
	_, err := s.SignDocuments(&eddsa)
	if err == nil || !strings.Contains(err.Error(), "eddsa-jcs-2022") ||
		!strings.Contains(err.Error(), CryptosuiteDocuments) {
		t.Errorf("eddsa-jcs-2022: %v", err)
	}
	_, err = s.SignDocuments(&DocumentsRequest{Snapshots: []Snapshot{{
		Kind: "x", Body: "{}", Proofs: []json.RawMessage{[]byte(`{"a":1}`)}}}})
	if err == nil || !strings.Contains(err.Error(), CryptosuiteDocuments) {
		t.Errorf("no cryptosuite: %v", err)
	}
}

// TestMultikeyMatchesThePlatformByteForByte renders the key of
// the vectors as the platform publishes it: 0x81 0x24 and the
// 49-byte compressed point, base58btc behind "z".
func TestMultikeyMatchesThePlatformByteForByte(t *testing.T) {
	v := loadP384Vectors(t)
	multikey := Multikey(&v.key(t).PublicKey)
	if len(multikey) != 51 || multikey[0] != 0x81 || multikey[1] != 0x24 {
		t.Errorf("multikey = %x", multikey)
	}
	if got := "z" + base58.Encode(multikey); got != v.PublicKeyMultibase {
		t.Errorf("multibase\n got %s\nwant %s", got, v.PublicKeyMultibase)
	}
}

// TestBaseTupleMatchesThePlatformByteForByte builds the 147
// bytes the workspace key signs and verifies what the platform's
// code signed: the base signature over the tuple, and every
// statement signature under the proof-scoped key.
func TestBaseTupleMatchesThePlatformByteForByte(t *testing.T) {
	v := loadP384Vectors(t)
	multikey := unbase64(t, v.BaseProof.ScopedMultikey)
	tuple := BaseTuple(unbase64(t, v.BaseProof.ProofHash), multikey,
		unbase64(t, v.BaseProof.MandatoryHash))
	if len(tuple) != 147 || !bytes.Equal(tuple,
		unbase64(t, v.BaseProof.BaseTuple)) {
		t.Fatalf("the tuple is %d bytes and differs from the platform's",
			len(tuple))
	}
	if !verifyES384(&v.key(t).PublicKey, tuple,
		unbase64(t, v.BaseProof.BaseSignature)) {
		t.Error("the platform's base signature does not verify")
	}
	scoped := publicKeyFromMultikey(t, multikey)
	if len(v.BaseProof.Signatures) != len(v.BaseProof.NonMandatory) {
		t.Fatalf("%d signatures for %d statements",
			len(v.BaseProof.Signatures), len(v.BaseProof.NonMandatory))
	}
	for i, statement := range v.BaseProof.NonMandatory {
		if !verifyES384(scoped, []byte(statement),
			unbase64(t, v.BaseProof.Signatures[i])) {
			t.Errorf("the platform's signature of statement %d does not "+
				"verify", i)
		}
	}
}

// TestBaseProofRoundTrip signs the base proof request as posted
// and verifies every component the way the platform does: the
// base signature with the workspace key over the tuple, each
// statement with the proof-scoped key taken from the multikey.
func TestBaseProofRoundTrip(t *testing.T) {
	v := loadP384Vectors(t)
	req := v.baseProofRequest(t)
	if len(req.BaseProof.NonMandatory) != len(v.BaseProof.NonMandatory) ||
		req.BaseProof.NonMandatory[0] != v.BaseProof.NonMandatory[0] {
		t.Fatalf("the posted statements differ from the vectors: %q",
			req.BaseProof.NonMandatory)
	}
	resp, err := v.signer(t).SignBaseProof(req)
	if err != nil {
		t.Fatal(err)
	}
	c := resp.BaseProof
	publicKey := unbase64(t, c.PublicKey)
	scoped := publicKeyFromMultikey(t, publicKey)
	tuple := BaseTuple(unbase64(t, v.BaseProof.ProofHash), publicKey,
		unbase64(t, v.BaseProof.MandatoryHash))
	if len(tuple) != 147 || !verifyES384(&v.key(t).PublicKey, tuple,
		unbase64(t, c.BaseSignature)) {
		t.Error("the base signature does not verify with the workspace key")
	}
	if len(c.Signatures) != len(v.BaseProof.NonMandatory) {
		t.Fatalf("%d signatures for %d statements", len(c.Signatures),
			len(v.BaseProof.NonMandatory))
	}
	for i, statement := range v.BaseProof.NonMandatory {
		if !verifyES384(scoped, []byte(statement),
			unbase64(t, c.Signatures[i])) {
			t.Errorf("statement %d does not verify with the scoped key", i)
		}
	}
	// A second proof gets a key of its own.
	again, _ := v.signer(t).SignBaseProof(req)
	if again.BaseProof.PublicKey == c.PublicKey {
		t.Error("the proof-scoped key was reused")
	}
}

func TestBaseProofRefusals(t *testing.T) {
	v := loadP384Vectors(t)
	s := v.signer(t)
	cases := map[string]*BaseProofRequest{
		"cryptosuite": {Cryptosuite: CryptosuiteDocuments,
			BaseProof: v.baseProofRequest(t).BaseProof},
		"short hash": {Cryptosuite: CryptosuiteBaseProof,
			BaseProof: BaseProof{ProofHash: "AAAA",
				MandatoryHash: v.BaseProof.MandatoryHash}},
		"base64": {Cryptosuite: CryptosuiteBaseProof,
			BaseProof: BaseProof{ProofHash: "%%%",
				MandatoryHash: v.BaseProof.MandatoryHash}},
	}
	for name, req := range cases {
		if _, err := s.SignBaseProof(req); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestBaseProofRefusesSHA256Hashes proves a 32-byte hash, what a
// platform signing on P-256 sends, is refused in either place.
func TestBaseProofRefusesSHA256Hashes(t *testing.T) {
	v := loadP384Vectors(t)
	s := v.signer(t)
	sha256Hash := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for name, base := range map[string]BaseProof{
		"proof_hash": {ProofHash: sha256Hash,
			MandatoryHash: v.BaseProof.MandatoryHash},
		"mandatory_hash": {ProofHash: v.BaseProof.ProofHash,
			MandatoryHash: sha256Hash},
	} {
		_, err := s.SignBaseProof(&BaseProofRequest{
			Cryptosuite: CryptosuiteBaseProof, BaseProof: base})
		if err == nil || !strings.Contains(err.Error(), name+" is 32 bytes") ||
			!strings.Contains(err.Error(), "48") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestNewRefusesEveryOtherKey proves no signer exists over a key
// on another curve, a key of another kind, or no key.
func TestNewRefusesEveryOtherKey(t *testing.T) {
	old := loadVectors(t)
	p256, err := ParsePrivateKey([]byte(old.P256PrivatePEM))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(p256.(*ecdsa.PrivateKey)); err == nil ||
		!strings.Contains(err.Error(), "P-256") {
		t.Errorf("P-256: %v", err)
	}
	if _, err := New(nil); err == nil {
		t.Error("no key was accepted")
	}
	ed, err := ParsePrivateKey([]byte(old.Ed25519PrivatePEM))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := P384Key(ed.(ed25519.PrivateKey)); err == nil ||
		!strings.Contains(err.Error(), "Ed25519") {
		t.Errorf("Ed25519: %v", err)
	}
}

func TestSignES384RefusesAnotherCurve(t *testing.T) {
	p256, err := ParsePrivateKey([]byte(loadVectors(t).P256PrivatePEM))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SignES384(p256.(*ecdsa.PrivateKey), []byte("x")); err == nil {
		t.Error("a P-256 key signed ES384")
	}
}
