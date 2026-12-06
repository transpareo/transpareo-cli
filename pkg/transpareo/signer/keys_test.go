package signer

import (
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateMakesAP384Key(t *testing.T) {
	key, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if key.Curve != elliptic.P384() {
		t.Errorf("curve = %s", key.Curve.Params().Name)
	}
}

// TestLoadReadsBothPEMForms loads a key as keygen writes it
// (PKCS#8) and as OpenSSL's ecparam writes it (SEC 1).
func TestLoadReadsBothPEMForms(t *testing.T) {
	key, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pkcs8 := filepath.Join(dir, "pkcs8.pem")
	if err := WritePrivateKey(pkcs8, key, false); err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	sec1 := filepath.Join(dir, "sec1.pem")
	block := &pem.Block{Type: "EC PRIVATE KEY", Bytes: der}
	if err := os.WriteFile(sec1, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{pkcs8, sec1} {
		loaded, err := Load(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if !loaded.Equal(key) {
			t.Errorf("%s: another key came back", path)
		}
	}
}

// TestLoadRefusesTheKeysOfEarlierSigners proves a P-256 and an
// Ed25519 key file are refused with what the file holds and what
// the customer does next.
func TestLoadRefusesTheKeysOfEarlierSigners(t *testing.T) {
	v := loadVectors(t)
	dir := t.TempDir()
	for name, pemText := range map[string]string{
		"P-256":   v.P256PrivatePEM,
		"Ed25519": v.Ed25519PrivatePEM,
	} {
		path := filepath.Join(dir, name+".pem")
		if err := os.WriteFile(path, []byte(pemText), 0o600); err != nil {
			t.Fatal(err)
		}
		key, err := Load(path)
		if key != nil || err == nil {
			t.Fatalf("%s: loaded", name)
		}
		for _, want := range []string{path, name + " key", "P-384",
			"generate a new key", "transpareo signer keygen"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %q lacks %q", name, err, want)
			}
		}
	}
}

func TestLoadNamesAMissingOrBrokenFile(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "none.pem")
	if _, err := Load(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	broken := filepath.Join(dir, "broken.pem")
	if err := os.WriteFile(broken, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(broken); err == nil ||
		!strings.Contains(err.Error(), broken) {
		t.Errorf("broken file: %v", err)
	}
}
