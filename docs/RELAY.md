# Running the relay

`rankfile-relay` is one static binary (about 7 MB) that uses only the Go standard library. All state lives in one JSON file, written atomically. It is sized for friends, a club or a mesh (hundreds of users), not a public service.

## Flags

Every flag also has an environment variable.

| Flag | Env | Default | What |
|---|---|---|---|
| `-addr` | `RANKFILE_ADDR` | `:8080` | Listen address |
| `-data` | `RANKFILE_DATA` | `rankfile-data.json` | Data file (mode 0600) |
| `-name` | `RANKFILE_NAME` | `Rankfile relay` | Name shown in the app |
| `-app-origin` | `RANKFILE_APP_ORIGINS` | `https://skillfulhacking.github.io` | Comma-separated origins of the web app that may use this relay. Emailed links can only point at these. `*` allows any page to call the API, but links still need an explicit origin. |
| `-public-url` | `RANKFILE_PUBLIC_URL` | from the request | How browsers reach the relay; put in invite and sign-in links |
| `-web` | `RANKFILE_WEB_DIR` | off | Serve the built web app from this directory (mesh mode) |
| `-open-signup` | `RANKFILE_OPEN_SIGNUP=1` | off | Allow name-only accounts. Trusted networks only. |
| `-rp-id` | `RANKFILE_RP_ID` | off | Turns on passkeys. Must be the web app's hostname. |
| `-smtp-host` / `-smtp-port` / `-smtp-user` / `-smtp-from` / `-smtp-tls` | `RANKFILE_SMTP_*` | off | Email for magic links and invites. The password goes in `RANKFILE_SMTP_PASSWORD` only. |
| `-tls-cert` / `-tls-key` | `RANKFILE_TLS_*` | off | Serve HTTPS directly; otherwise put it behind a reverse proxy |
| `-trust-proxy` | `RANKFILE_TRUST_PROXY=1` | off | Trust `X-Forwarded-For` and `X-Forwarded-Proto` (only behind your own proxy) |

## Recipes

**Internet relay for the GitHub Pages app** (behind Caddy or nginx with TLS):
```sh
rankfile-relay -public-url https://relay.example.net \
  -app-origin https://skillfulhacking.github.io \
  -rp-id skillfulhacking.github.io \
  -smtp-host smtp.example.net -smtp-user chess@example.net -smtp-from 'Rankfile <chess@example.net>' \
  -trust-proxy
```
The Pages site is HTTPS, so browsers will only talk to an HTTPS (`wss://`) relay from it.

**Mesh node / LAN** (the relay serves the app; no internet anywhere):
```sh
rankfile-relay -web ./web -open-signup -name "Mesh chess" -app-origin http://chess.local.mesh:8080
```
People browse to `http://chess.local.mesh:8080` and the app connects to the relay it came from. With no SMTP server, magic links are printed in the relay log. Passkeys need a secure context (HTTPS or `localhost`), so on plain-HTTP meshes use name-only sign-up or magic links.

**systemd:** see `deploy/rankfile-relay.service` (sandboxed, `DynamicUser`).

**Docker:** `docker build -f relay/Dockerfile -t rankfile-relay . && docker run -p 8080:8080 -v rankfile:/data rankfile-relay -open-signup`

## Security notes

- Sessions are random 256-bit bearer tokens. The relay stores only their SHA-256 hashes, and the same goes for magic-link and invite tokens. Magic links are single-use (15 min); invite links are single-use (24 h) and can be revoked.
- WebSocket auth uses the `Sec-WebSocket-Protocol` header (`bearer.<token>`), so tokens never appear in URLs or access logs.
- CORS and WebSocket `Origin` checks follow `-app-origin`. Emailed links may only point at an allowed origin, so the relay can't be used as an open redirect.
- `/magic/start` gives the same answer whether or not an account exists. It is rate-limited per IP and per address; so are guest sign-ups, invites and WebSocket messages.
- **Passkeys** are implemented in `internal/webauthn` using only the standard library. It supports ES256, EdDSA and RS256 with attestation `none`, and checks type, challenge, origin, the cross-origin flag, the RP ID hash, user presence, the signature and signature-counter regressions. It has unit tests, negative tests and a CBOR fuzz target. It was written this way because this build environment couldn't fetch third-party modules. If you'd rather use a widely audited library, `go-webauthn/webauthn` drops in behind the same two functions.
- **Game integrity:** the relay enforces turn order, move format, ply sequence and the clocks (time is measured on the server; a flag claim is checked against server time). It does **not** check chess legality, and it trusts the mover's client to report checkmate or stalemate. That suits friendly play; don't run rated tournaments on it.
