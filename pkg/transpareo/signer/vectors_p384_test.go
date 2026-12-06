package signer

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/transpareo/transpareo-cli/pkg/transpareo/signer/internal/base58"
	"github.com/transpareo/transpareo-cli/pkg/transpareo/signer/internal/jcs"
)

// p384Vectors is testdata/platform_vectors_p384.json, written by
// the platform: a test-only P-384 key, both request bodies as
// posted, and the values the platform's own code made on the way
// to its signatures.
type p384Vectors struct {
	PrivatePEM         string `json:"p384_private_pem"`
	PublicPEM          string `json:"p384_public_pem"`
	PublicKeyMultibase string `json:"public_key_multibase"`
	Documents          struct {
		Request   string `json:"request"`
		Snapshots []struct {
			Kind   string `json:"kind"`
			Body   string `json:"body"`
			Proofs []struct {
				Cryptosuite     string `json:"cryptosuite"`
				CanonicalConfig string `json:"canonical_config"`
				HashData        string `json:"hash_data"`
				ProofValue      string `json:"proof_value"`
			} `json:"proofs"`
		} `json:"snapshots"`
	} `json:"documents"`
	BaseProof struct {
		Request        string   `json:"request"`
		ProofHash      string   `json:"proof_hash"`
		MandatoryHash  string   `json:"mandatory_hash"`
		NonMandatory   []string `json:"non_mandatory"`
		ScopedMultikey string   `json:"scoped_multikey"`
		BaseTuple      string   `json:"base_tuple"`
		BaseSignature  string   `json:"base_signature"`
		Signatures     []string `json:"signatures"`
	} `json:"base_proof"`
}

func loadP384Vectors(t *testing.T) *p384Vectors {
	t.Helper()
	data, err := os.ReadFile("testdata/platform_vectors_p384.json")
	if err != nil {
		t.Fatal(err)
	}
	var v p384Vectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

func (v *p384Vectors) documentsRequest(t *testing.T) *DocumentsRequest {
	t.Helper()
	var req DocumentsRequest
	if err := json.Unmarshal([]byte(v.Documents.Request), &req); err != nil {
		t.Fatal(err)
	}
	return &req
}

func (v *p384Vectors) baseProofRequest(t *testing.T) *BaseProofRequest {
	t.Helper()
	var req BaseProofRequest
	if err := json.Unmarshal([]byte(v.BaseProof.Request), &req); err != nil {
		t.Fatal(err)
	}
	return &req
}

func unbase64(t *testing.T, encoded string) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// proofValueBytes takes a proof value apart: "z" and base58btc.
func proofValueBytes(t *testing.T, value string) []byte {
	t.Helper()
	if len(value) == 0 || value[0] != 'z' {
		t.Fatalf("proof value %q does not open with z", value)
	}
	raw, err := base58.Decode(value[1:])
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestHashDataMatchesThePlatformByteForByte builds the message of
// every whole-document proof from the request as posted: the
// canonical proof configuration, and the 96 bytes of its SHA-384
// followed by the SHA-384 of the body.
func TestHashDataMatchesThePlatformByteForByte(t *testing.T) {
	v := loadP384Vectors(t)
	req := v.documentsRequest(t)
	if len(req.Snapshots) != len(v.Documents.Snapshots) {
		t.Fatalf("%d snapshots in the request, %d in the vectors",
			len(req.Snapshots), len(v.Documents.Snapshots))
	}
	for i, snap := range req.Snapshots {
		want := v.Documents.Snapshots[i]
		if snap.Body != want.Body || len(snap.Proofs) != len(want.Proofs) {
			t.Fatalf("snapshot %d differs from the vectors", i)
		}
		bodyDigest := sha512.Sum384([]byte(snap.Body))
		for j, config := range snap.Proofs {
			canonical, err := jcs.Canonical(config)
			if err != nil {
				t.Fatal(err)
			}
			if string(canonical) != want.Proofs[j].CanonicalConfig {
				t.Errorf("snapshot %d, proof %d: canonical config\n got %s\n"+
					"want %s", i, j, canonical, want.Proofs[j].CanonicalConfig)
			}
			got := HashData(canonical, bodyDigest[:])
			if len(got) != 96 || !bytes.Equal(got,
				unbase64(t, want.Proofs[j].HashData)) {
				t.Errorf("snapshot %d, proof %d: hash data is %d bytes and "+
					"differs from the platform's", i, j, len(got))
			}
		}
	}
}
