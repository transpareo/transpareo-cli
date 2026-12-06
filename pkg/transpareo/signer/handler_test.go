package signer

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(t *testing.T, v *p384Vectors) (*httptest.Server, *bytes.Buffer) {
	t.Helper()
	ver := NewVerifier(loadVectors(t).platformKey(t))
	ver.AllowUnsigned = true
	var log bytes.Buffer
	h := Handler(v.signer(t), ver, HandlerOptions{Path: "/sign",
		Logger: slog.New(slog.NewTextHandler(&log, nil))})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, &log
}

func post(t *testing.T, url string, body string) (int, []byte) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q", ct)
	}
	return resp.StatusCode, data
}

// TestHandlerServesBothShapes posts the two bodies the platform
// sends for a P-384 key and verifies the answers in the shape
// the platform reads them.
func TestHandlerServesBothShapes(t *testing.T) {
	v := loadP384Vectors(t)
	srv, log := serve(t, v)
	pub := &v.key(t).PublicKey

	status, data := post(t, srv.URL+"/sign", v.Documents.Request)
	var documents DocumentsResponse
	if err := json.Unmarshal(data, &documents); err != nil || status != 200 ||
		len(documents.Signatures) != len(v.Documents.Snapshots) {
		t.Fatalf("documents: %d %s", status, data)
	}
	for i, want := range v.Documents.Snapshots {
		got := documents.Signatures[i]
		if got.Kind != want.Kind || len(got.ProofValues) != 1 ||
			!verifyES384(pub, unbase64(t, want.Proofs[0].HashData),
				proofValueBytes(t, got.ProofValues[0])) {
			t.Errorf("snapshot %d: %+v", i, got)
		}
	}

	status, data = post(t, srv.URL+"/sign", v.BaseProof.Request)
	var base BaseProofResponse
	if err := json.Unmarshal(data, &base); err != nil || status != 200 {
		t.Fatalf("base proof: %d %s", status, data)
	}
	publicKey := unbase64(t, base.BaseProof.PublicKey)
	tuple := BaseTuple(unbase64(t, v.BaseProof.ProofHash), publicKey,
		unbase64(t, v.BaseProof.MandatoryHash))
	if !verifyES384(pub, tuple, unbase64(t, base.BaseProof.BaseSignature)) ||
		len(base.BaseProof.Signatures) != len(v.BaseProof.NonMandatory) {
		t.Errorf("base proof: %s", data)
	}

	if !strings.Contains(log.String(), "kind=documents") ||
		!strings.Contains(log.String(), `kind="base proof"`) {
		t.Errorf("log = %s", log.String())
	}
}

func TestHandlerRefusals(t *testing.T) {
	srv, _ := serve(t, loadP384Vectors(t))
	cases := []struct {
		name, method, path, body string
		status                   int
	}{
		{"route", "POST", "/other", "{}", 404},
		{"method", "GET", "/sign", "", 405},
		{"not json", "POST", "/sign", "nope", 422},
		{"neither shape", "POST", "/sign", `{"x":1}`, 422},
		{"unknown suite", "POST", "/sign", `{"cryptosuite":"x"}`, 422},
		{"bad base proof", "POST", "/sign",
			`{"cryptosuite":"ecdsa-sd-2023","base_proof":{}}`, 422},
		{"documents of another suite", "POST", "/sign",
			loadVectors(t).SignedRequest.Body, 422},
		{"too large", "POST", "/sign",
			`{"snapshots":[{"body":"` + strings.Repeat("x", MaxBodyBytes) +
				`"}]}`, 413},
	}
	for _, c := range cases {
		req, _ := http.NewRequest(c.method, srv.URL+c.path,
			strings.NewReader(c.body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != c.status || !strings.Contains(string(data),
			`"error"`) {
			t.Errorf("%s: %d %s", c.name, resp.StatusCode, data)
		}
	}
}

func TestHandlerRequiresTheSignature(t *testing.T) {
	v := loadP384Vectors(t)
	h := Handler(v.signer(t), NewVerifier(loadVectors(t).platformKey(t)),
		HandlerOptions{Path: "/sign"})
	srv := httptest.NewServer(h)
	defer srv.Close()
	status, data := post(t, srv.URL+"/sign", v.Documents.Request)
	if status != 401 || !strings.Contains(string(data), "signature") {
		t.Errorf("unsigned: %d %s", status, data)
	}
}
