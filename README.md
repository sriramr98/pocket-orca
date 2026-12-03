# Hosted Orca

Hosted Orca lets one user run persistent coding agents and **Orca Workspaces** on a remote **Orca Host** and control its lifecycle from a phone, without keeping a laptop powered on.

## Architecture

1. **Orca Host (`host/`):** Runs the headless Orca server (`orca-ide serve --supervise --no-pairing`) inside a Debian container on Fly.io (`sin`) with a Fly Volume mounted at `/data` for **Host State** (`$HOME`, repositories, **Orca Workspaces**, agent state, and `/etc/machine-id`). It has zero public IP addresses and runs a private 6PN helper (`orca-host-helper` on port `7070`) for **Orca Relay** status and **Orca Pairing**.
2. **Lifecycle Controller (`controller/`):** A scale-to-zero Go HTTP service on Fly.io (`sin`) behind a provider-neutral **Host Provider** interface. It holds a 20-year deploy token scoped only to the **Orca Host** Fly App and exposes `POST /pair`, `GET /status`, `POST /wake`, `POST /stop`, `GET /snapshots`, `POST /snapshots`, `POST /replace`, `DELETE /replace/old`, `GET /host/relay`, and `POST /host/pair`.
3. **Lifecycle App (`app/`):** A Flutter mobile app that pairs with the **Lifecycle Controller**, shows **Orca Host** status, runs **Wake**, **Stop**, and two-step **Host Replacement**, checks **Orca Relay** status, and creates **Orca Pairing** links for **Orca Mobile**.
4. **Setup CLI (`setup/`):** A Go tool that reads a **Host Manifest**, bakes its **Toolchain** into the **Orca Host** image, creates both Fly Apps on the same isolated 6PN network, creates both Fly Volumes, sets secrets, deploys both containers, applies **Configuration** to **Host State**, prints the **Controller Pairing** QR code, and guides **Orca Relay** sign-in and GitHub PAT setup.

## Prerequisites

- [flyctl](https://fly.io/docs/flyctl/install/) installed and signed in (`fly auth login`)
- Go `1.27+`
- Flutter SDK (for installing the **Lifecycle App** over USB debugging)

## Host Manifest

The **Host Manifest** (`host.yaml`) declares everything your **Orca Host** needs: the **Toolchain** baked into its image, the **Configuration** applied to **Host State**, and the **Credentials** it will use (declared but not yet injected). Pass it to setup with `--manifest`:

```yaml
version: "1"

toolchain:
  languages:            # installed via mise, version-pinned
    go: "1.27.1"
    node: "22"
  sdks:                 # dedicated installers, version-pinned
    flutter: "3.44.2"
    android:
      platforms: ["35"]
      build-tools: ["35.0.0"]
  harnesses:            # package managers (claude-code | opencode)
    claude-code: latest
    opencode: latest
  run:                  # arbitrary shell run at image build
    - "curl -fsSL https://example.com/install | sh"

configuration:
  git:
    name: "Your Name"
    email: "you@example.com"
  dotfiles: "https://github.com/you/dotfiles"

credentials:            # declared only — injection is deferred
  - name: "GH_TOKEN"
    type: "pat"
```

- `version` must be `"1"`.
- `toolchain.languages` and `toolchain.sdks` require pinned versions (no bare `latest`).
- `toolchain.harnesses` accepts `claude-code` and `opencode` with a version or `latest`; `toolchain.run` is an escape hatch for anything else.
- `configuration` is non-secret: the git identity is applied to **Host State**, and `dotfiles` (an `http(s)` URL) is cloned to `$HOME/.dotfiles`.
- `credentials` are declared only; automatic injection is deferred (the `--github-pat` flag still handles the GitHub PAT today).

## Quick Start

### 1. Deploy to Fly.io

Run the setup tool from `setup/`:

```sh
cd setup
go run ./cmd/setup \
  --controller-app <controller-app-name> \
  --host-app <host-app-name> \
  --org personal \
  --region sin \
  --manifest host.yaml
```

> On the Fly.io Free plan (5 GB maximum volume size), add `--host-volume-gb 5`.

The command prints a **Controller Pairing** QR code, URL, and pairing code.

Re-running setup is idempotent: it rebuilds and redeploys the **Orca Host** image only when the **Toolchain** changed, and always re-applies **Configuration** to **Host State**.

### 2. Install and pair the Lifecycle App

Connect your phone over USB debugging and run:

```sh
cd app
flutter run
```

Scan the **Controller Pairing** QR code (or enter the URL and code manually).

### 3. Sign in to Orca Relay

Wake the **Orca Host** from the **Lifecycle App**, then sign in to **Orca Relay** once from your Mac:

```sh
fly ssh console -a <host-app-name> -C "sh -lc 'orca-ide auth login'"
```

After you sign in, **Orca Relay** status shows `Signed in` inside the **Lifecycle App**, and you can tap **Pair Orca Mobile** to generate an `orca://...` pairing link for **Orca Mobile**.

## Running Tests

```sh
./host/entrypoint_test.sh
(cd host/helper && go test -count=1 ./... && go vet ./...)
(cd controller && go test -count=1 ./... && go vet ./...)
(cd setup && go test -count=1 ./... && go vet ./...)
(cd app && flutter analyze && flutter test)
```

## Key Documents

- [GLOSSARY.md](./GLOSSARY.md) — Canonical domain terms.
- [docs/adr/](./docs/adr/) — Architecture decisions (`0001`–`0005`).
- [docs/research/](./docs/research/) — Verified platform research (Fly.io, Orca Linux, Flutter, GitHub).
