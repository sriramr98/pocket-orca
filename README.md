# Hosted Orca

Hosted Orca lets one user run persistent coding agents and **Orca Workspaces** on a remote **Orca Host** and control its lifecycle from a phone, without keeping a laptop powered on.

## Architecture

1. **Orca Host (`host/`):** Runs the headless Orca server (`orca-ide serve --supervise --no-pairing`) inside a Debian container on Fly.io (`sin`) with a Fly Volume mounted at `/data`, or inside Docker on an `x86_64` AWS EC2 instance with an encrypted EBS volume mounted at `/data`. The **Orca Host** holds **Host State** (`$HOME`, repositories, **Orca Workspaces**, agent state, and `/etc/machine-id`) and accepts zero inbound public connections. On Fly.io, a private 6PN helper (`orca-host-helper` on port `7070`) serves **Orca Relay** status and **Orca Pairing**; on AWS, AWS SSM handles these calls.
2. **Lifecycle Controller (`controller/`):** A scale-to-zero Go HTTP service behind a provider-neutral **Host Provider** interface (Fly.io Machines or AWS Lambda Function URL + DynamoDB + EC2). It exposes `POST /pair`, `GET /status`, `POST /wake`, `POST /stop`, `GET /snapshots`, `POST /snapshots`, `POST /replace`, `DELETE /replace/old`, `GET /host/relay`, and `POST /host/pair`.
3. **Lifecycle App (`app/`):** A Flutter mobile app that pairs with the **Lifecycle Controller**, shows **Orca Host** status, runs **Wake**, **Stop**, and two-step **Host Replacement**, checks **Orca Relay** status, and creates **Orca Pairing** links for **Orca Mobile**.
4. **Host CLI (`cli/`):** The `orca-host` CLI reads a **Host Manifest** (`host.yaml`), deploys the **Lifecycle Controller** and **Orca Host** to Fly.io or AWS, saves **Installation** settings under `~/.config/hosted-orca/config.json`, prints the **Controller Pairing** QR code and `orca-lifecycle://` link, and manages `status`, `wake`, `stop`, `pair`, `ssh`, `list`, `use`, and `destroy`.

## Prerequisites

- Go `1.27+`
- Flutter SDK (for installing the **Lifecycle App** over USB debugging)
- For Fly.io: [flyctl](https://fly.io/docs/flyctl/install/) installed and signed in (`fly auth login`)
- For AWS: an AWS account (run `orca-host aws setup` to save access keys in the separate `hosted-orca` profile without changing `[default]`), plus `aws` CLI and Session Manager plugin for interactive `orca-host ssh` (non-interactive `orca-host ssh <command>` calls AWS SSM directly)

## Host Manifest

The **Host Manifest** (`host.yaml`) declares the **Toolchain** baked into the **Orca Host** image, the non-secret **Configuration** applied to **Host State**, and the local **Credentials** synced to Fly secrets during `deploy`. See [docs/host-manifest.md](./docs/host-manifest.md) for the full schema and examples.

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

credentials:            # local secret files synced during deploy
  - name: "GH_TOKEN"
    type: "pat"
    path: "~/.config/hosted-orca/secrets/gh-token"
```

- `version` must be `"1"`.
- `toolchain.languages` and `toolchain.sdks` require pinned versions (no bare `latest`).
- `toolchain.harnesses` accepts `claude-code` and `opencode` with a version or `latest`; `toolchain.run` is an escape hatch for anything else.
- `configuration` is non-secret: the git identity is applied to **Host State**, and `dotfiles` (an `http(s)` URL) is cloned to `$HOME/.dotfiles`.
- `credentials` lists secret env var names, types (`pat`, `api-key`, `login`), and optional local `path` values (for example `~/.config/hosted-orca/secrets/gh-token`). During `deploy`, `orca-host` reads each file and syncs it to Fly secrets and **Host State** without storing secret values in `host.yaml`.

## Quick Start

### 1. Deploy to Fly.io or AWS

Run `orca-host` from `cli/` (or install it with `make install-cli`):

```sh
cd cli
go run . init
go run . deploy
```

To deploy to AWS instead of Fly.io, first set up AWS credentials and check IAM permissions (this saves keys in the separate `hosted-orca` profile so `[default]` stays unchanged):

```sh
cd cli
go run . aws setup
go run . aws check --region ap-south-1
go run . deploy --provider aws --region ap-south-1 --instance-type t3.medium
```

- `aws setup` guides you through three options: upload the CloudFormation template ([docs/aws/deployer-iam.yaml](./docs/aws/deployer-iam.yaml)) in the AWS Console, create the `hosted-orca-deployer` IAM user from an existing admin profile (`--method provision`), or paste IAM access keys.
- `aws check` verifies active AWS credentials and checks all required IAM permissions before deploy.
- `aws policy --region ap-south-1` prints the minimal IAM policy JSON, and `aws template` prints the CloudFormation template YAML.
- Pass `--aws-profile <name>` to `deploy` to select a custom AWS profile. If you omit `--aws-profile`, `deploy` uses the saved **Installation** profile, the `hosted-orca` profile if it exists, or the standard AWS credential chain.

- On AWS, the **Lifecycle Controller** deploys as an `arm64` Lambda function with a public Function URL and a DynamoDB state table (`<name>-controller-state`). The **Orca Host** runs on an `x86_64` EC2 instance with an encrypted `gp3` EBS volume (20 GB by default) and zero open inbound ports. When you **Stop** the **Orca Host**, EC2 compute charges stop and only EBS storage remains.
- On AWS, `orca-host ssh "<command>"` runs inside the `orca-host` container over AWS SSM. Interactive `orca-host ssh` opens an interactive SSM session (`aws ssm start-session`).

- `init` asks only for the mandatory setup items: agent harnesses (`claude-code`, `opencode`), optional local secret files under `~/.config/hosted-orca/secrets/`, and Git identity (`user.name`, `user.email`), then writes `host.yaml` with commented examples for adding languages or SDKs manually (pass `--yes` to write defaults non-interactively; see [examples/host.yaml](./examples/host.yaml) for a full sample).
- `deploy` reads `./host.yaml`, matches it to its **Installation** automatically (or creates a new **Installation** named `orca-<6-hex>` if unbound), derives `<name>-controller` and `<name>-host`, and saves the **Installation** to `~/.config/hosted-orca/config.json`. Commands run in a folder with no `host.yaml` fall back to the active `current` **Installation**.
- When running `go run . deploy` inside this repository (`dev` build), `orca-host` builds from local `controller/` and `host/` folders automatically; released builds pull pre-built GHCR images (overrideable with `--local-build`, `--controller-image`, or `--host-image`).
- Re-running `deploy` needs no flags. To manage your **Installation** later, run `orca-host status`, `orca-host pair`, `orca-host wake`, `orca-host stop`, `orca-host ssh`, `orca-host list`, `orca-host use <name>`, or `orca-host destroy`.
- Enable shell autocomplete with `orca-host completion bash` (or `zsh`, `fish`, `powershell`).

> On the Fly.io Free plan (5 GB maximum volume size), `--host-volume-gb 5` is the default.

The command prints a **Controller Pairing** QR code, `orca-lifecycle://` pairing link, URL, and pairing code.

### 2. Install and pair the Lifecycle App

Connect your phone over USB debugging and run:

```sh
cd app
flutter run
```

Scan the **Controller Pairing** QR code, paste the `orca-lifecycle://` pairing link, or enter the URL and code manually. Run `orca-host pair` anytime to generate a fresh pairing code without redeploying.

### 3. Sign in to Orca Relay

Wake the **Orca Host** from the **Lifecycle App** (or run `orca-host wake`), then sign in to **Orca Relay** once from your Mac:

```sh
orca-host ssh "orca-ide auth login"
```

After you sign in, **Orca Relay** status shows `Signed in` inside the **Lifecycle App**, and you can tap **Pair Orca Mobile** to generate an `orca://...` pairing link for **Orca Mobile**.

## Running Tests and Lint

```sh
make test
make lint
```

You can also run each suite directly:

```sh
./host/entrypoint_test.sh
(cd host/helper && go test -count=1 ./... && go vet ./...)
(cd controller && go test -count=1 ./... && go vet ./...)
(cd cli && go test -count=1 ./... && go vet ./...)
(cd app && flutter analyze && flutter test)
```

## Key Documents

- [GLOSSARY.md](./GLOSSARY.md) — Canonical domain terms.
- [docs/host-manifest.md](./docs/host-manifest.md) — Complete `host.yaml` property reference.
- [docs/aws/deployer-iam.yaml](./docs/aws/deployer-iam.yaml) — CloudFormation template that creates the AWS deployer IAM user and minimal IAM policy.
- [docs/adr/](./docs/adr/) — Architecture decisions (`0001`–`0008`).
- [docs/research/](./docs/research/) — Verified platform research (Fly.io, Orca Linux, Flutter, GitHub).
