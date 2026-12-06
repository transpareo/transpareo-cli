package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/transpareo/transpareo-cli/internal/output"
	"github.com/transpareo/transpareo-cli/pkg/transpareo/signer"
)

// The key file keygen writes and serve reads by default.
const signerKeyFile = "p384.pem"

// The key files of an earlier signer, which a key directory may
// still hold, and the options that named them. serve keeps the
// options registered and hidden to refuse them with the steps to
// the new key, where an unknown option would print the usage only.
var (
	earlierKeyFiles = []string{"p256.pem", "ed25519.pem"}
	earlierKeyFlags = []string{"p256-key", "ed25519-key"}
)

// newKeySteps is what replaces the keys of an earlier signer.
const newKeySteps = "run `transpareo signer keygen` and paste the public " +
	"key it prints into the field \"P-384 public key (PEM)\" on the " +
	"signing keys page of the application manager"

func (a *App) signerCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "signer",
		Short: "Run the signing endpoint of a workspace that holds its own key",
		Long: `A workspace that brings its own key signs its passports itself:
the platform sends what is to be signed to an HTTPS endpoint the
workspace runs and reads the signatures back. These commands make
the key and run that endpoint.

The workspace holds one P-384 key. It signs every passport and
every other document the workspace signs, and it never leaves the
machine.`,
		Example: "  transpareo signer keygen\n" +
			"  transpareo signer serve --platform-key platform.pem",
	}
	cmd.Annotations = map[string]string{annotationOperator: "true"}
	cmd.AddCommand(a.signerKeygenCommand(), a.signerServeCommand())
	return cmd
}

// signerDir is where keygen writes and serve reads by default.
func (a *App) signerDir() string {
	return filepath.Join(a.ConfigDir, "signer")
}

func (a *App) signerKeygenCommand() *cobra.Command {
	var dir string
	var force bool
	cmd := &cobra.Command{
		Use:   "keygen [--dir <path>] [--force]",
		Short: "Write the P-384 key and print its public half",
		Long: `Writes p384.pem, readable by its owner only, and prints the public
key as PEM. Paste it into the field "P-384 public key (PEM)" on the
signing keys page of the application manager. The key signs every
passport and every other document the workspace signs. An existing
key file is kept unless --force is given.`,
		Example: "  transpareo signer keygen\n" +
			"  transpareo signer keygen --dir /etc/transpareo/signer --json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dir == "" {
				dir = a.signerDir()
			}
			return a.signerKeygen(dir, force)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "",
		"directory for the key file (default: signer under the config dir)")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing key file")
	return cmd
}

func (a *App) signerKeygen(dir string, force bool) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := signer.Generate()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, signerKeyFile)
	if err := signer.WritePrivateKey(path, key, force); err != nil {
		if errors.Is(err, os.ErrExist) {
			return output.Exit(output.ExitUsage, fmt.Errorf("%s exists; "+
				"repeat with --force to replace it", path))
		}
		return err
	}
	public, err := signer.PublicPEM(key)
	if err != nil {
		return err
	}
	printer := a.Printer()
	if printer.JSONMode() {
		return printer.Print(map[string]any{
			"p384": map[string]string{"path": path,
				"publicKey": string(public)},
		})
	}
	_, err = fmt.Fprintf(a.Stdout, "Key written to %s.\n\n"+
		"Paste the public key into the field \"P-384 public key (PEM)\" "+
		"on the\nsigning keys page of the application manager:\n\n%s",
		path, public)
	return err
}

func (a *App) signerServeCommand() *cobra.Command {
	var opts serveOptions
	cmd := &cobra.Command{
		Use: "serve --platform-key <pem | url> [--listen <addr>] " +
			"[--dir <path> | --key <pem>]",
		Short: "Serve the signing endpoint",
		Long: `Serves the route the platform calls at publish time. Every request
is checked against the platform's request-signing key before the
key of the workspace is touched: the signature over the request,
the timestamp within five minutes, the nonce never seen before.

--platform-key is the Ed25519 public key of the host that signs for
the workspace, as a PEM file or a URL fetched at start; on a URL a
rotation of that key is followed.

Without --tls-cert and --tls-key the endpoint speaks plain HTTP
for a reverse proxy that terminates TLS. The platform needs an
https URL that resolves to a public address either way.

The endpoint signs with one P-384 key. --dir is the directory
keygen wrote p384.pem to. --key names the key file itself, under
any name, and wins over --dir.

Four settings are read from the environment when the command line
leaves them out: TRANSPAREO_PLATFORM_KEY, TRANSPAREO_SIGNER_HOST,
TRANSPAREO_SIGNER_LISTEN and TRANSPAREO_SIGNER_DIR. That is how
the systemd unit of the packages and the container image are
configured.

Behind a reverse proxy the Host header and the path must reach the
endpoint as the platform signed them: the host of the registered
URL, or --host names it, and the path the URL carries as --path.

--allow-unsigned accepts requests without the platform signature.
It exists for a development platform and must never be set on an
endpoint a real workspace registered.`,
		Example: "  transpareo signer serve --platform-key platform.pem\n" +
			"  transpareo signer serve --dir /etc/transpareo/signer " +
			"--platform-key " +
			"https://acme.example.com/.well-known/transpareo-signing-key.pem " +
			"--listen :8443 --tls-cert cert.pem --tls-key key.pem",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, name := range earlierKeyFlags {
				if cmd.Flags().Changed(name) {
					return output.Exit(output.ExitUsage, errEarlierKeyFlags)
				}
			}
			a.serveEnvironment(cmd.Flags(), &opts)
			return a.signerServe(cmd.Context(), opts)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.dir, "dir", "", "directory of the key file "+
		"[TRANSPAREO_SIGNER_DIR] (default: signer under the config dir)")
	f.StringVar(&opts.key, "key", "",
		"P-384 private key PEM (default: "+signerKeyFile+" under --dir)")
	for _, name := range earlierKeyFlags {
		f.String(name, "", "")
		// The flag was registered on the line above.
		_ = f.MarkHidden(name)
	}
	f.StringVar(&opts.platformKey, "platform-key", "", "the platform's "+
		"request-signing public key: a PEM file or a URL "+
		"[TRANSPAREO_PLATFORM_KEY]")
	f.StringVar(&opts.host, "host", "", "host name of the registered "+
		"endpoint URL, when the proxy rewrites the Host header "+
		"[TRANSPAREO_SIGNER_HOST]")
	f.StringVar(&opts.listen, "listen", "127.0.0.1:8443",
		"address to listen on [TRANSPAREO_SIGNER_LISTEN]")
	f.StringVar(&opts.path, "path", "/sign", "the one route served")
	f.StringVar(&opts.tlsCert, "tls-cert", "", "TLS certificate PEM")
	f.StringVar(&opts.tlsKey, "tls-key", "", "TLS private key PEM")
	f.BoolVar(&opts.allowUnsigned, "allow-unsigned", false,
		"accept requests without the platform signature (development only)")
	return cmd
}

// serveEnvironment fills what the command line left out from
// the environment, so a systemd unit and a container image need
// no flags of their own. A named option always wins.
func (a *App) serveEnvironment(flags *pflag.FlagSet, opts *serveOptions) {
	for _, setting := range []struct {
		name, flag string
		value      *string
	}{
		{"TRANSPAREO_PLATFORM_KEY", "platform-key", &opts.platformKey},
		{"TRANSPAREO_SIGNER_HOST", "host", &opts.host},
		{"TRANSPAREO_SIGNER_LISTEN", "listen", &opts.listen},
		{"TRANSPAREO_SIGNER_DIR", "dir", &opts.dir},
	} {
		if value := a.Getenv(setting.name); value != "" &&
			!flags.Changed(setting.flag) {
			*setting.value = value
		}
	}
}

type serveOptions struct {
	dir, key, platformKey string
	host, listen, path    string
	tlsCert, tlsKey       string
	allowUnsigned         bool
}

// errEarlierKeyFlags answers a run that names a key file the way
// an earlier signer took it.
var errEarlierKeyFlags = errors.New("--p256-key and --ed25519-key name key " +
	"files this signer cannot sign with: it holds one P-384 key; remove " +
	"both options, " + newKeySteps + "; --key names the new key file, " +
	"--dir its directory")

// handlerTimeout bounds one request, inside the platform's
// fifteen-second budget for the whole call.
const handlerTimeout = 10 * time.Second

func (a *App) signerServe(ctx context.Context, opts serveOptions) error {
	dir := opts.dir
	if dir == "" {
		dir = a.signerDir()
	}
	if (opts.tlsCert == "") != (opts.tlsKey == "") {
		return output.Exit(output.ExitUsage,
			errors.New("--tls-cert and --tls-key go together"))
	}
	if opts.platformKey == "" && !opts.allowUnsigned {
		return output.Exit(output.ExitUsage, errors.New("--platform-key is "+
			"required; --allow-unsigned serves a development platform without it"))
	}
	workspace, err := loadSigner(dir, opts.key)
	if err != nil {
		return output.Exit(output.ExitAPI, err)
	}
	verifier, err := a.signerVerifier(ctx, opts)
	if err != nil {
		return output.Exit(output.ExitAPI, err)
	}
	logger := slog.New(slog.NewTextHandler(a.Stderr, nil))
	handler := signer.Handler(workspace, verifier,
		signer.HandlerOptions{Path: opts.path, Logger: logger})
	server := &http.Server{
		Addr:              opts.listen,
		Handler:           http.TimeoutHandler(handler, handlerTimeout, ""),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       handlerTimeout,
		WriteTimeout:      handlerTimeout + time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	listener, err := net.Listen("tcp", opts.listen)
	if err != nil {
		return output.Exit(output.ExitAPI, err)
	}
	scheme := "http"
	if opts.tlsCert != "" {
		scheme = "https"
	}
	logger.Info("signing endpoint ready", "url",
		scheme+"://"+listener.Addr().String()+opts.path,
		"unsigned", opts.allowUnsigned)
	done := make(chan error, 1)
	go func() {
		if opts.tlsCert != "" {
			done <- server.ServeTLS(listener, opts.tlsCert, opts.tlsKey)
			return
		}
		done <- server.Serve(listener)
	}()
	select {
	case err := <-done:
		return output.Exit(output.ExitAPI, err)
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(),
			handlerTimeout)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

// loadSigner reads the workspace key: the file named, or the
// one keygen writes under dir. A missing file says which and how
// to make it.
func loadSigner(dir, named string) (*signer.Signer, error) {
	path := named
	if path == "" {
		path = filepath.Join(dir, signerKeyFile)
	}
	key, err := signer.Load(path)
	if errors.Is(err, os.ErrNotExist) && named == "" {
		return nil, missingKey(err, dir)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w; run `transpareo signer keygen` first", err)
	}
	if err != nil {
		return nil, err
	}
	return signer.New(key)
}

// missingKey explains a key directory without the key file. One
// that holds the key files of an earlier signer gets the steps
// to the new key, after the names of the files found.
func missingKey(err error, dir string) error {
	var found []string
	for _, name := range earlierKeyFiles {
		if _, statErr := os.Stat(filepath.Join(dir, name)); statErr == nil {
			found = append(found, name)
		}
	}
	if len(found) == 0 {
		return fmt.Errorf("%w; run `transpareo signer keygen` first, or name "+
			"the key file with --key or its directory with --dir", err)
	}
	return fmt.Errorf("%w; the directory holds %s of an earlier signer, "+
		"which this one cannot sign with: %s, then start the endpoint again",
		err, strings.Join(found, " and "), newKeySteps)
}
