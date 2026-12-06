# Running the signer in a container

`ghcr.io/transpareo/transpareo-signer` is the signing endpoint as
an image, for a workspace that runs containers. The deb, rpm and
apk carry the same endpoint as a systemd unit. It is built from the
same release as the binary, for amd64 and arm64, on a distroless
base: no shell, no package manager, nothing in it but the
endpoint and the certificate authorities it needs to fetch the
platform's key. What the endpoint is and what it signs is in
[the signing endpoint](signer.md); the server-with-nginx variant
is [the Ubuntu runbook](signer-ubuntu.md).

## The image

```
docker pull ghcr.io/transpareo/transpareo-signer:latest
```

Every image is signed with Sigstore, like the release checksums.
Verify it before you run it:

```
cosign verify ghcr.io/transpareo/transpareo-signer:latest \
  --certificate-identity-regexp 'https://github.com/transpareo/transpareo-cli/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Pin an exact version in anything that runs unattended, so an
upgrade is a change you make.

## Key

The image carries `transpareo` itself, so it can write the key,
but the entry point has to be moved aside for the one command:

```
mkdir keys
docker run --rm --user "$(id -u):$(id -g)" \
  --entrypoint /usr/bin/transpareo \
  -v "$PWD/keys":/keys \
  ghcr.io/transpareo/transpareo-signer:latest \
  signer keygen --dir /keys
```

`--user` gives you the key file, `keys/p384.pem`; without it
the image's account owns it. Paste the public half it prints
into the field **P-384 public key (PEM)** on the signing keys
page. The one key signs every passport and every other document
the workspace signs. The private half stays in `keys/`, mode
0600, and nothing uploads it.

Release 2.0 is a breaking change: the image signs with one P-384
key and reads neither `p256.pem` nor `ed25519.pem` of a 1.x
image. [Upgrading from 1.x](#upgrading-from-1x) has the steps.

## Run it

```
docker run -d --name transpareo-signer --restart unless-stopped \
  --user "$(id -u):$(id -g)" \
  -p 127.0.0.1:8443:8443 \
  -v "$PWD/keys":/keys:ro \
  -e TRANSPAREO_PLATFORM_KEY=https://acme.transpareo.com/.well-known/transpareo-signing-key.pem \
  -e TRANSPAREO_SIGNER_HOST=signer.example.com \
  ghcr.io/transpareo/transpareo-signer:latest
```

The three settings are the ones the systemd unit uses.
`TRANSPAREO_PLATFORM_KEY` carries the workspace host, the one
from the address bar of the application manager.
`TRANSPAREO_SIGNER_HOST` is the host name registered in the BYOK
form, which the proxy in front replaces on the way in.
`TRANSPAREO_SIGNER_LISTEN` defaults to `0.0.0.0:8443` in the
image, and the port mapping keeps that reachable from the host
only. The key is read from `/keys/p384.pem`;
`TRANSPAREO_SIGNER_DIR` moves the directory, and `--key <path>`
after the image name names a key file under another name.

The same as a compose file:

```yaml
services:
  signer:
    image: ghcr.io/transpareo/transpareo-signer:latest
    restart: unless-stopped
    user: "1000:1000"
    ports:
      - "127.0.0.1:8443:8443"
    volumes:
      - ./keys:/keys:ro
    environment:
      TRANSPAREO_PLATFORM_KEY: https://acme.transpareo.com/.well-known/transpareo-signing-key.pem
      TRANSPAREO_SIGNER_HOST: signer.example.com
```

## TLS in front

The platform registers an `https` URL, so something has to
terminate TLS: nginx or Caddy on the host, or the ingress of the
cluster. The nginx block, what each line in it is for, the
certificate and the firewall are in
[the Ubuntu runbook](signer-ubuntu.md); with the container
listening on `127.0.0.1:8443` the block is the same, and
`proxy_set_header Host $host` matters just as much, because the
platform signs each request for the registered host name.

## The key has to be readable

The image runs as a non-root account, so a key file that only
another account can read stops it before it serves anything:

```
open /keys/p384.pem: permission denied
```

Either run with `--user` naming the owner of the key, as above,
or give the file to the image's account (uid 65532). In
Kubernetes, mount it as a Secret with `defaultMode: 0400` and
set `runAsUser` and `fsGroup` in the pod's security context to
the same id.

One thing to know about health checks there: the endpoint answers
`405` to anything but POST, and an `httpGet` probe counts that as
a failure. Use a `tcpSocket` probe on 8443, and leave the real
proof to the test button on the signing keys page.

## Operating it

```
docker logs -f transpareo-signer
```

One line per request: the kind, the elapsed time and the
outcome, never a key and never a body. The endpoint is in the
publish path, so an uptime monitor pointed at
`https://signer.example.com/sign` expecting 405 tells you before
a publish does.

Upgrading is a pull and a recreate; the key is on a volume and
stays put. Rotating it: generate a new key into a second
directory, paste the new public half into
**P-384 public key (PEM)**, then point the volume at the new
directory and recreate the container. Do the last two steps back
to back, because between them the platform holds the new public
key while the endpoint still signs with the old one.

## Upgrading from 1.x

A 1.x image read `p256.pem` and `ed25519.pem`. A 2.x image
signs with one P-384 key and stops at start while the volume
holds only the old files; the log says so. The platform changes
in step: after its switch it refuses P-256 and Ed25519 keys, and
the signing keys page has one field, **P-384 public key (PEM)**.

1. Pull the 2.x image.
2. Run the `keygen` command from [Key](#key) on the same `keys`
   directory. It writes `p384.pem` beside the old files.
3. Paste the public half it prints into
   **P-384 public key (PEM)** and save.
4. Recreate the container and press the test button.
5. When the test passes, delete `p256.pem` and `ed25519.pem`.

A container started with `--p256-key` or `--ed25519-key` stops
with a message naming these steps. Remove both options.
