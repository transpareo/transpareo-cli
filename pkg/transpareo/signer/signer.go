package signer

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/transpareo/transpareo-cli/pkg/transpareo/signer/internal/base58"
	"github.com/transpareo/transpareo-cli/pkg/transpareo/signer/internal/jcs"
)

// CryptosuiteBaseProof names the request shape that asks for a
// selective-disclosure base proof.
const CryptosuiteBaseProof = "ecdsa-sd-2023"

// CryptosuiteDocuments is the suite every proof configuration of
// a documents request names.
const CryptosuiteDocuments = "ecdsa-jcs-2019"

// fieldBytes is the width of a P-384 coordinate, and so of r and
// of s in a raw signature; a SHA-384 digest is as wide.
const fieldBytes = 48

// p384MultikeyPrefix opens the multikey form of a P-384 public
// key: the varint of 0x1201, followed by the compressed point.
var p384MultikeyPrefix = []byte{0x81, 0x24}

// DocumentsRequest asks for whole-document signatures: one proof
// value per proof configuration of each snapshot.
type DocumentsRequest struct {
	RequestedAt string     `json:"requested_at"`
	Snapshots   []Snapshot `json:"snapshots"`
}

// Snapshot is one canonical document with the proof
// configurations to sign it under.
type Snapshot struct {
	Kind   string            `json:"kind"`
	Body   string            `json:"body"`
	Proofs []json.RawMessage `json:"proofs"`
}

// DocumentsResponse carries the proof values, one entry per
// snapshot in request order.
type DocumentsResponse struct {
	Signatures []Signature `json:"signatures"`
}

// Signature is the proof values of one snapshot, base58btc
// behind a "z", in the order of its proof configurations.
type Signature struct {
	Kind        string   `json:"kind"`
	ProofValues []string `json:"proofValues"`
}

// BaseProofRequest asks for the signed components of an
// ecdsa-sd-2023 base proof.
type BaseProofRequest struct {
	RequestedAt string    `json:"requested_at"`
	Cryptosuite string    `json:"cryptosuite"`
	BaseProof   BaseProof `json:"base_proof"`
}

// BaseProof is what the platform hashed and canonicalised: the
// two 48-byte SHA-384 digests base64, and the non-mandatory
// N-Quad statements as sent.
type BaseProof struct {
	ProofHash     string   `json:"proof_hash"`
	MandatoryHash string   `json:"mandatory_hash"`
	NonMandatory  []string `json:"non_mandatory"`
}

// BaseProofResponse carries the components, every value base64.
type BaseProofResponse struct {
	BaseProof BaseProofComponents `json:"base_proof"`
}

// BaseProofComponents are the multikey public key of the
// proof-scoped key, the base signature by the workspace key,
// and one proof-scoped signature per statement.
type BaseProofComponents struct {
	PublicKey     string   `json:"public_key"`
	BaseSignature string   `json:"base_signature"`
	Signatures    []string `json:"signatures"`
}

// Signer holds the workspace's key and answers both request
// shapes.
type Signer struct {
	key *ecdsa.PrivateKey
}

// New returns a Signer over the workspace key, which must be on
// P-384.
func New(key *ecdsa.PrivateKey) (*Signer, error) {
	if _, err := P384Key(key); err != nil {
		return nil, err
	}
	return &Signer{key: key}, nil
}

// SignDocuments signs SHA-384(JCS(proofConfig)) followed by
// SHA-384(body) for every proof configuration of every snapshot.
// A configuration naming another suite than ecdsa-jcs-2019 is
// refused.
func (s *Signer) SignDocuments(req *DocumentsRequest) (*DocumentsResponse,
	error) {
	if len(req.Snapshots) == 0 {
		return nil, errors.New("the request carries no snapshots")
	}
	resp := &DocumentsResponse{}
	for i, snap := range req.Snapshots {
		if len(snap.Proofs) == 0 {
			return nil, fmt.Errorf("snapshot %d carries no proof "+
				"configurations", i)
		}
		bodyDigest := sha512.Sum384([]byte(snap.Body))
		values := make([]string, 0, len(snap.Proofs))
		for j, config := range snap.Proofs {
			value, err := s.proofValue(config, bodyDigest[:])
			if err != nil {
				return nil, fmt.Errorf("snapshot %d, proof %d: %w", i, j, err)
			}
			values = append(values, value)
		}
		resp.Signatures = append(resp.Signatures,
			Signature{Kind: snap.Kind, ProofValues: values})
	}
	return resp, nil
}

// proofValue signs one proof configuration over a document
// digest.
func (s *Signer) proofValue(config json.RawMessage, documentDigest []byte) (
	string, error) {
	canonical, err := jcs.Canonical(config)
	if err != nil {
		return "", err
	}
	var named struct {
		Cryptosuite string `json:"cryptosuite"`
	}
	if err := json.Unmarshal(config, &named); err != nil {
		return "", err
	}
	if named.Cryptosuite != CryptosuiteDocuments {
		return "", fmt.Errorf("the configuration names cryptosuite %q; the "+
			"key signs under %s", named.Cryptosuite, CryptosuiteDocuments)
	}
	return ProofValue(s.key, HashData(canonical, documentDigest))
}

// HashData is the ecdsa-jcs-2019 message of a P-384 key: the
// SHA-384 digest of the canonical proof configuration followed
// by the SHA-384 digest of the document, 96 bytes.
func HashData(canonicalConfig, documentDigest []byte) []byte {
	configDigest := sha512.Sum384(canonicalConfig)
	return append(configDigest[:], documentDigest...)
}

// ProofValue signs hashData with the P-384 key and encodes the
// signature as the cryptosuite asks: base58btc behind "z".
func ProofValue(key *ecdsa.PrivateKey, hashData []byte) (string, error) {
	sig, err := SignES384(key, hashData)
	if err != nil {
		return "", err
	}
	return "z" + base58.Encode(sig), nil
}

// SignBaseProof generates a P-384 key for this one proof, signs
// every non-mandatory statement with it, and signs the tuple of
// proof hash, proof-scoped public key and mandatory hash with
// the workspace key.
func (s *Signer) SignBaseProof(req *BaseProofRequest) (*BaseProofResponse,
	error) {
	if req.Cryptosuite != CryptosuiteBaseProof {
		return nil, fmt.Errorf("unsupported cryptosuite %q", req.Cryptosuite)
	}
	proofHash, err := digest(req.BaseProof.ProofHash, "proof_hash")
	if err != nil {
		return nil, err
	}
	mandatoryHash, err := digest(req.BaseProof.MandatoryHash, "mandatory_hash")
	if err != nil {
		return nil, err
	}
	scoped, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, err
	}
	publicKey := Multikey(&scoped.PublicKey)
	baseSignature, err := SignES384(s.key, BaseTuple(proofHash, publicKey,
		mandatoryHash))
	if err != nil {
		return nil, err
	}
	signatures := make([]string, 0, len(req.BaseProof.NonMandatory))
	for _, statement := range req.BaseProof.NonMandatory {
		sig, err := SignES384(scoped, []byte(statement))
		if err != nil {
			return nil, err
		}
		signatures = append(signatures, base64.StdEncoding.EncodeToString(sig))
	}
	return &BaseProofResponse{BaseProof: BaseProofComponents{
		PublicKey:     base64.StdEncoding.EncodeToString(publicKey),
		BaseSignature: base64.StdEncoding.EncodeToString(baseSignature),
		Signatures:    signatures,
	}}, nil
}

// BaseTuple is the message the workspace key signs: the proof
// hash, the multikey of the proof-scoped public key and the
// mandatory hash, concatenated, 147 bytes.
func BaseTuple(proofHash, publicKey, mandatoryHash []byte) []byte {
	tuple := make([]byte, 0, len(proofHash)+len(publicKey)+len(mandatoryHash))
	tuple = append(tuple, proofHash...)
	tuple = append(tuple, publicKey...)
	return append(tuple, mandatoryHash...)
}

// Multikey renders a P-384 public key as the multicodec prefix
// followed by the compressed point, 51 bytes: 0x02 or 0x03 for
// the parity of y, then x.
func Multikey(pub *ecdsa.PublicKey) []byte {
	uncompressed, err := pub.Bytes()
	if err != nil || len(uncompressed) != 1+2*fieldBytes {
		// A key made by this package or accepted by P384Key always
		// renders; anything else is on another curve.
		panic("signer: the public key is on another curve than P-384")
	}
	x, y := uncompressed[1:1+fieldBytes], uncompressed[1+fieldBytes:]
	out := make([]byte, 0, len(p384MultikeyPrefix)+1+fieldBytes)
	out = append(out, p384MultikeyPrefix...)
	out = append(out, 0x02+y[len(y)-1]&1)
	return append(out, x...)
}

// SignES384 signs data with SHA-384 and a P-384 key and answers
// the raw signature the cryptosuites use: r then s, 96 bytes.
func SignES384(key *ecdsa.PrivateKey, data []byte) ([]byte, error) {
	if _, err := P384Key(key); err != nil {
		return nil, err
	}
	sum := sha512.Sum384(data)
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return nil, err
	}
	sig := make([]byte, 2*fieldBytes)
	r.FillBytes(sig[:fieldBytes])
	s.FillBytes(sig[fieldBytes:])
	return sig, nil
}

func digest(encoded, name string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%s is not base64: %w", name, err)
	}
	if len(raw) != sha512.Size384 {
		return nil, fmt.Errorf("%s is %d bytes; a P-384 key signs a SHA-384 "+
			"hash of %d", name, len(raw), sha512.Size384)
	}
	return raw, nil
}
