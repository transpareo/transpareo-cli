package signer

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

// keygenAdvice tells the customer what to do with a key file
// the signer refuses.
const keygenAdvice = "the signer signs with a P-384 key only, so generate " +
	"a new key with `transpareo signer keygen` and register its public " +
	"key in the application manager"

// Generate mints the workspace key: ECDSA on P-384, the one key
// that signs both the passport's selective-disclosure proof and
// whole-document proofs.
func Generate() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
}

// ParsePrivateKey reads a PEM private key: PKCS#8 as keygen
// writes it, or the SEC 1 form of an OpenSSL-made EC key.
func ParsePrivateKey(data []byte) (any, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no PEM block found")
	}
	switch block.Type {
	case "PRIVATE KEY":
		return x509.ParsePKCS8PrivateKey(block.Bytes)
	case "EC PRIVATE KEY":
		return x509.ParseECPrivateKey(block.Bytes)
	}
	return nil, fmt.Errorf("unexpected PEM block %q", block.Type)
}

// Load reads the workspace key at path. A key on P-256 or
// Ed25519, as earlier signers held them, is refused with what
// the file holds and how to replace it.
func Load(path string) (*ecdsa.PrivateKey, error) {
	key, err := loadKey(path)
	if err != nil {
		return nil, err
	}
	p384, err := P384Key(key)
	if err != nil {
		return nil, fmt.Errorf("%s holds %s; %s", path, keyKind(key),
			keygenAdvice)
	}
	return p384, nil
}

// P384Key answers key as the ECDSA P-384 private key the signer
// takes, and refuses every other key by its kind.
func P384Key(key any) (*ecdsa.PrivateKey, error) {
	ec, ok := key.(*ecdsa.PrivateKey)
	if !ok || ec == nil || ec.Curve != elliptic.P384() {
		return nil, fmt.Errorf("the signer takes a P-384 key, got %s",
			keyKind(key))
	}
	return ec, nil
}

// keyKind names a private key for a refusal: "a P-256 key".
func keyKind(key any) string {
	switch k := key.(type) {
	case *ecdsa.PrivateKey:
		if k != nil {
			return "a " + k.Curve.Params().Name + " key"
		}
	case ed25519.PrivateKey:
		return "an Ed25519 key"
	}
	return "no key it can use"
}

func loadKey(path string) (any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := ParsePrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return key, nil
}

// ParsePublicKey reads a PEM public key (SubjectPublicKeyInfo),
// the form the platform publishes its request-signing key in.
func ParsePublicKey(data []byte) (any, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, errors.New("no PUBLIC KEY block found")
	}
	return x509.ParsePKIXPublicKey(block.Bytes)
}

// ParseEd25519PublicKey reads the PEM of an Ed25519 public key.
func ParseEd25519PublicKey(data []byte) (ed25519.PublicKey, error) {
	key, err := ParsePublicKey(data)
	if err != nil {
		return nil, err
	}
	ed, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("not an Ed25519 public key")
	}
	return ed, nil
}

// PrivatePEM renders a private key as PKCS#8 PEM.
func PrivatePEM(key any) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		nil
}

// PublicPEM renders the public half of a private key as
// SubjectPublicKeyInfo PEM, what the application manager's BYOK
// form takes.
func PublicPEM(key any) ([]byte, error) {
	var pub any
	switch k := key.(type) {
	case *ecdsa.PrivateKey:
		pub = &k.PublicKey
	case ed25519.PrivateKey:
		pub = k.Public()
	default:
		return nil, fmt.Errorf("unsupported key type %T", key)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}),
		nil
}

// WritePrivateKey writes a key as PKCS#8 PEM readable by its
// owner only, and refuses to replace an existing file unless
// force is set.
func WritePrivateKey(path string, key any, force bool) error {
	data, err := PrivatePEM(key)
	if err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if !force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
