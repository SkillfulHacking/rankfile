# Rankfile

Two-player chess in the browser. It plays over the internet, across a local mesh network, or pass-and-play on one screen with no connection at all.

- **Web app** (`web/`): a static, installable app hosted on GitHub Pages. No framework. Once loaded it works fully offline, because a service worker caches everything, fonts included.
- **Relay** (`relay/`): one small Go binary with no third-party dependencies. It handles accounts, online/away/offline presence, invites and online games. Run it on a VPS, a Raspberry Pi, or a mesh node. It can also serve the web app itself, so a mesh needs nothing from the internet.

## Ways to play

| Mode | Needs | How |
|---|---|---|
| Hot-seat | Nothing | **PLAY** → two people share one screen. Works offline. |
| Online | A relay reachable from both players | Sign in, then challenge anyone online from the **LOBBY**. |
| Mesh / LAN | A relay on the mesh (`-web` mode) | Browse to the relay's address. The app finds the relay it was served from, so there's nothing to configure. |

### Invites
- **The other person is online:** a challenge pops up on their screen. It shows the time control and colors, with Accept and Decline, and expires after 60 s.
- **The other person is away or offline:** the lobby shows **SEND LINK** instead. You get a single-use link (24 h) as a URL and a QR code, and can optionally email it. Opening the link signs them in (by magic link if they're new) and drops them straight into the game.

### Sign-in
- **Magic links** by email. If the relay has no SMTP server (common on a mesh), the link is written to the relay's log for the operator to hand over.
- **Passkeys.** Add one under Settings → Account, then sign in with Face ID, Touch ID, Windows Hello or a security key.
- **Name-only accounts**, only when the relay is started with `-open-signup`. Meant for trusted LANs and meshes.

## Themes

Two themes ship, both on the "Signal" layout: ruled panels, huge condensed clocks and a move table.

| Theme | Look | Pieces |
|---|---|---|
| **Night Shift** | Dark, neon lime and violet | **Cyber**: chamfered, angular, glowing edges |
| **Pop Block** | Light, cobalt, hard shadows | **Toon**: chunky, cel-shaded cartoon |

Each theme has accent variants. **Follow the season** swaps theme and accent by date: winter is Night Shift/Frost, spring Pop/Garden, summer Pop/Tomato, autumn Night Shift/Amber. Themes are plain data. See [docs/THEMES.md](docs/THEMES.md) to add one.

The piece artwork is original to this project and released under **CC0**; see [web/PIECES-LICENSE.md](web/PIECES-LICENSE.md). Fonts (Archivo, JetBrains Mono) are SIL OFL and bundled.

## Quick start

```sh
# Web app (dev server on :5173)
cd web && npm ci && npm run dev

# Relay, serving the built app on a LAN/mesh with name-only sign-up
cd web && npm run build
cd ../relay && go run . -web ../web/dist -open-signup -app-origin http://192.168.1.50:8080
```

Then open `http://<that machine>:8080`.

Pointing the GitHub Pages app at a relay: **Settings → Relay**, paste the address, **TEST**, **SAVE**. Each relay keeps its own sign-in. Invite links carry the relay address, so a friend who opens one connects automatically after a one-tap confirmation.

Full relay docs (flags, email, passkeys, TLS, systemd, Docker, mesh nodes): [docs/RELAY.md](docs/RELAY.md).

## Development

```sh
cd web && npm test && npm run build       # vitest + typecheck + build
cd relay && go vet ./... && go test -race ./...
```

CI builds and deploys the web app to Pages on every push to `main` (Settings → Pages → Source must be **GitHub Actions**). It also builds relay binaries for linux amd64, arm64, armv7, mips and mipsle, plus macOS and Windows, each bundled with the web app. Pushing a `v*` tag publishes a release.

## License

Code: MIT. Piece artwork: CC0. Fonts: SIL OFL 1.1.
