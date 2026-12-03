# Hosted Orca

Hosted Orca lets one user run persistent coding agents and **Orca Workspaces** on a remote **Orca Host** and control its lifecycle from a phone, without keeping a laptop powered on.

> **Status:** MVP implementation complete on branch `feat/hosted-orca-mvp` (Go, Flutter, and container entrypoint checks pass; live Fly.io deployment awaits Mac setup).

## How the MVP Works

1. **Orca Host (Fly.io, `sin`):** Runs the headless Orca server (`orca-ide serve --supervise --no-pairing`) inside a container with a 40 GB Fly Volume for **Host State** (`$HOME`, repositories, **Orca Workspaces**, agent state, and `/etc/machine-id`). It opens no public ports and connects through Orca Relay (or Tailscale).
2. **Lifecycle Controller (Fly.io, `sin`):** A scale-to-zero Go HTTP service behind a provider-neutral **Host Provider** interface. It holds a Fly deploy token limited to the **Orca Host** Fly App and exposes `status`, `wake`, `stop`, snapshot, and `replace` actions.
3. **Lifecycle App (Flutter, USB debugging):** A small mobile app that pairs with the **Lifecycle Controller**, shows **Orca Host** status, runs **Wake**, **Stop**, and manual **Host Replacement**, and hands off coding work to Orca Mobile.
4. **One-time Mac setup:** Deploys both Fly Apps, sets up **Controller Pairing**, configures scoped GitHub access, signs in to Orca Relay, and prints the initial **Orca Pairing** offer.

## Key Documents

- [GLOSSARY.md](./GLOSSARY.md) — Canonical domain terms.
- [docs/adr/](./docs/adr/) — Architecture decisions (`0001`–`0004`).
- [docs/research/](./docs/research/) — Verified platform research (Fly.io, Orca Linux, Flutter, GitHub).
- [.scratch/hosted-orca-mvp/spec.md](./.scratch/hosted-orca-mvp/spec.md) — MVP specification (`ready-for-agent`).
