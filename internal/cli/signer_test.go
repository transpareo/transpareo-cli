package cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/transpareo/transpareo-cli/pkg/transpareo/signer"
)

func TestSignerKeygenWritesKeysAndPrintsPublicHalves(t *testing.T) {
	h := newHarness(t)
	h.terminal = true
	dir := filepath.Join(t.TempDir(), "keys")
	out, errOut, code := h.run("signer", "keygen", "--dir", dir)
	if code != 0 {
		t.Fatalf("keygen: %d %s%s", code, out, errOut)
	}
	if !strings.Contains(out, `"P-384 public key (PEM)"`) ||
		strings.Count(out, "-----BEGIN PUBLIC KEY-----") != 1 {
		t.Errorf("out = %s", out)
	}
	info, err := os.Stat(filepath.Join(dir, "p384.pem"))
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no owner-only mode to check.
	if perm := info.Mode().Perm(); perm != 0o600 &&
		runtime.GOOS != "windows" {
		t.Errorf("p384.pem mode = %o", perm)
	}
	if _, err := signer.Load(filepath.Join(dir, "p384.pem")); err != nil {
		t.Error(err)
	}

	// A second run keeps the keys unless forced.
	out, errOut, code = h.run("signer", "keygen", "--dir", dir)
	if code != 2 || !strings.Contains(out+errOut, "--force") {
		t.Errorf("without --force: %d %s%s", code, out, errOut)
	}
	h.terminal = false
	before, _ := os.ReadFile(filepath.Join(dir, "p384.pem"))
	out, _, code = h.run("signer", "keygen", "--dir", dir, "--force", "--json")
	if code != 0 {
		t.Fatalf("with --force: %d %s", code, out)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "p384.pem"))
	if string(before) == string(after) {
		t.Error("--force kept the old key")
	}
	var report map[string]map[string]string
	if err := json.Unmarshal([]byte(out), &report); err != nil ||
		report["p384"]["path"] != filepath.Join(dir, "p384.pem") ||
		!strings.HasPrefix(report["p384"]["publicKey"], "-----BEGIN") {
		t.Errorf("json = %s (%v)", out, err)
	}
}

// syncBuffer is a bytes.Buffer safe to read while the server
// goroutine writes its log to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestSignerServeSignsAndStops runs the endpoint on a free port
// with the platform signature turned off, signs a request
// through it, and stops it through the context.
func TestSignerServeSignsAndStops(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	if _, _, code := h.run("signer", "keygen", "--dir", dir); code != 0 {
		t.Fatal("keygen failed")
	}
	serveAndSign(t, h, "--dir", dir)
}

// TestSignerServeReadsTheKeyItIsGiven proves --key names the key
// file itself, under any name, and wins over --dir.
func TestSignerServeReadsTheKeyItIsGiven(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	if _, _, code := h.run("signer", "keygen", "--dir", dir); code != 0 {
		t.Fatal("keygen failed")
	}
	named := filepath.Join(t.TempDir(), "workspace.pem")
	if err := os.Rename(filepath.Join(dir, "p384.pem"), named); err != nil {
		t.Fatal(err)
	}
	serveAndSign(t, h, "--key", named, "--dir", dir)

	missing := filepath.Join(dir, "elsewhere.pem")
	out, errOut, code := h.run("signer", "serve", "--allow-unsigned",
		"--key", missing)
	message := errorMessage(t, out)
	if code != 1 || !strings.Contains(message, missing) ||
		!strings.Contains(message, "signer keygen") {
		t.Errorf("a missing --key: %d %s%s", code, out, errOut)
	}
}

// serveAndSign runs the endpoint on a free port with the platform
// signature turned off and the key named by args, signs a
// documents request through it, and stops it.
func serveAndSign(t *testing.T, h *harness, args ...string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stderr := &syncBuffer{}
	app := &App{Stdin: strings.NewReader(""), Stdout: io.Discard,
		Stderr: stderr, Getenv: func(string) string { return "" },
		ConfigDir: h.configDir, WorkDir: t.TempDir(), Stores: h.stores}
	done := make(chan int, 1)
	go func() {
		done <- Main(ctx, app, append([]string{"signer", "serve",
			"--allow-unsigned", "--listen", "127.0.0.1:0"}, args...))
	}()
	url := waitForURL(t, stderr, done)
	body := `{"snapshots":[{"kind":"test","body":"{}","proofs":[` +
		`{"cryptosuite":"ecdsa-jcs-2019"}]}]}`
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(data), `"z`) {
		t.Errorf("serve answered %d %s", resp.StatusCode, data)
	}
	if !strings.Contains(stderr.String(), "kind=documents") {
		t.Errorf("log = %s", stderr.String())
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("serve exited %d: %s", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func TestSignerServeNeedsKeysAndAPlatformKey(t *testing.T) {
	h := newHarness(t)
	out, errOut, code := h.run("signer", "serve", "--allow-unsigned",
		"--dir", t.TempDir())
	if code != 1 || !strings.Contains(out, "signer keygen") {
		t.Errorf("missing key: %d %s%s", code, out, errOut)
	}
	out, errOut, code = h.run("signer", "serve")
	if code != 2 || !strings.Contains(out, "--platform-key") {
		t.Errorf("no platform key: %d %s%s", code, out, errOut)
	}
	out, errOut, code = h.run("signer", "serve", "--platform-key", "x.pem",
		"--tls-cert", "c.pem")
	if code != 2 || !strings.Contains(out, "go together") {
		t.Errorf("half a TLS pair: %d %s%s", code, out, errOut)
	}

}

// TestSignerServeRefusesTheOptionsOfAnEarlierSigner proves a run
// that still names a P-256 or an Ed25519 key file stops with the
// steps to the new key, even when the option carries no value.
func TestSignerServeRefusesTheOptionsOfAnEarlierSigner(t *testing.T) {
	h := newHarness(t)
	for _, option := range []string{"--p256-key=named.pem",
		"--ed25519-key=named.pem", "--p256-key="} {
		out, errOut, code := h.run("signer", "serve", "--allow-unsigned",
			"--dir", t.TempDir(), option)
		message := errorMessage(t, out)
		for _, want := range []string{"signer keygen",
			`"P-384 public key (PEM)"`, "signing keys page", "--key"} {
			if code != 2 || !strings.Contains(message, want) {
				t.Errorf("%s lacks %q: %d %s%s", option, want, code, out,
					errOut)
			}
		}
	}
}

// TestSignerServeRecognisesTheDirectoryOfAnEarlierSigner proves a
// key directory that holds the two key files of an earlier signer
// and no P-384 key stops serve with what it found and the steps
// to the new key.
func TestSignerServeRecognisesTheDirectoryOfAnEarlierSigner(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	for _, name := range []string{"p256.pem", "ed25519.pem"} {
		err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
	out, errOut, code := h.run("signer", "serve", "--allow-unsigned",
		"--dir", dir)
	message := errorMessage(t, out)
	for _, want := range []string{"p256.pem", "ed25519.pem",
		"signer keygen", `"P-384 public key (PEM)"`} {
		if code != 1 || !strings.Contains(message, want) {
			t.Errorf("lacks %q: %d %s%s", want, code, out, errOut)
		}
	}
}

// TestSignerHelpSpeaksOfOneKey proves the help of the three
// commands names the one key file and the option for it, and
// neither the key files nor the options of an earlier signer.
func TestSignerHelpSpeaksOfOneKey(t *testing.T) {
	h := newHarness(t)
	var help string
	for _, command := range [][]string{{"signer"}, {"signer", "keygen"},
		{"signer", "serve"}} {
		out, errOut, code := h.run(append(command, "--help")...)
		if code != 0 {
			t.Fatalf("%v --help: %d %s%s", command, code, out, errOut)
		}
		help += out + errOut
	}
	for _, want := range []string{"p384.pem", "--key string",
		`"P-384 public key (PEM)"`, "every passport"} {
		if !strings.Contains(help, want) {
			t.Errorf("the help lacks %q", want)
		}
	}
	for _, stale := range []string{"p256", "P-256", "ed25519.pem",
		"ed25519-key", "one per curve", "two key", "the keys"} {
		if strings.Contains(help, stale) {
			t.Errorf("the help still says %q", stale)
		}
	}
}

// TestSignerServeRefusesAKeyOfAnEarlierSigner proves a P-256 key
// in the place of the workspace key stops serve with the advice
// to generate a new key.
func TestSignerServeRefusesAKeyOfAnEarlierSigner(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "p384.pem")
	if err := signer.WritePrivateKey(path, p256, false); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := h.run("signer", "serve", "--allow-unsigned",
		"--dir", dir)
	message := errorMessage(t, out)
	if code != 1 || !strings.Contains(message, "P-256 key") ||
		!strings.Contains(message, "signer keygen") {
		t.Errorf("a P-256 key: %d %s%s", code, out, errOut)
	}
}

// TestSignerServeReadsTheEnvironment proves the settings the
// systemd unit and the container image pass as environment
// variables reach the endpoint, and that an option still wins.
func TestSignerServeReadsTheEnvironment(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	h.env["TRANSPAREO_SIGNER_DIR"] = dir
	h.env["TRANSPAREO_SIGNER_LISTEN"] = "127.0.0.1:0"
	h.env["TRANSPAREO_SIGNER_HOST"] = "signer.example.com"

	// The key file is looked for under the directory the
	// environment names.
	out, errOut, code := h.run("signer", "serve", "--allow-unsigned")
	if code != 1 || !strings.Contains(errorMessage(t, out),
		filepath.Join(dir, "p384.pem")) {
		t.Errorf("TRANSPAREO_SIGNER_DIR: %d %s%s", code, out, errOut)
	}

	// An option on the command line wins over the environment.
	other := t.TempDir()
	out, errOut, code = h.run("signer", "serve", "--allow-unsigned",
		"--dir", other)
	if code != 1 || !strings.Contains(errorMessage(t, out),
		filepath.Join(other, "p384.pem")) {
		t.Errorf("--dir over the environment: %d %s%s", code, out, errOut)
	}

	// The platform key is a setting like the others, so an
	// endpoint configured by the environment alone is complete.
	delete(h.env, "TRANSPAREO_SIGNER_DIR")
	out, errOut, code = h.run("signer", "serve")
	if code != 2 || !strings.Contains(out, "--platform-key") {
		t.Errorf("no platform key: %d %s%s", code, out, errOut)
	}
	h.env["TRANSPAREO_PLATFORM_KEY"] = filepath.Join(dir, "platform.pem")
	out, errOut, code = h.run("signer", "serve")
	if code != 1 || strings.Contains(out, "--platform-key") {
		t.Errorf("TRANSPAREO_PLATFORM_KEY: %d %s%s", code, out, errOut)
	}
}

// waitForURL reads the "ready" line the server logs and answers
// the URL it names.
func waitForURL(t *testing.T, stderr *syncBuffer, done chan int) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case code := <-done:
			t.Fatalf("serve exited early with %d: %s", code, stderr.String())
		default:
		}
		for _, line := range strings.Split(stderr.String(), "\n") {
			if i := strings.Index(line, "url=http://"); i >= 0 {
				return strings.Fields(line[i+4:])[0]
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the server never reported its address")
	return ""
}

// TestSignerStaysOutOfTheSkill proves the assistant's skill does
// not name the operator commands.
func TestSignerStaysOutOfTheSkill(t *testing.T) {
	app := &App{Getenv: func(string) string { return "" }}
	skill, err := os.ReadFile("../../skills/transpareo/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := app.FillReference(string(skill), app.Root())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rendered, "transpareo signer") {
		t.Error("the skill names the signer")
	}
	if !strings.Contains(rendered, "transpareo tasks wait") {
		t.Error("the skill lost an ordinary command")
	}
}
