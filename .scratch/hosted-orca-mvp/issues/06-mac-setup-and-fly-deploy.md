# 06: One-time Mac setup and Fly.io deployment

**What to build:** Fly.io deployment configuration for both Fly Apps (`sin`) and a one-time Mac Go setup command-line tool that provisions the **Installation**, deploys the **Lifecycle Controller** and **Orca Host**, sets up **Controller Pairing** with a terminal QR code, and walks the user through Orca Relay login, fine-grained GitHub PAT setup, and initial **Orca Pairing**.

**Blocked by:** 01: Headless Orca Host container with persistent Host State, 05: Snapshots and two-step Host Replacement

**Status:** resolved

- [x] Fly.io app configuration defines the scale-to-zero HTTPS **Lifecycle Controller** (`shared-cpu-1x`, 256 MB RAM, 1 GB volume in `sin`) and the no-public-IP **Orca Host** (`shared-cpu-2x`, 4 GB RAM, 40 GB volume in `sin`).
- [x] Go setup command-line tool creates both Fly Apps, creates the 1 GB and 40 GB Fly Volumes with daily snapshots, generates an app-scoped Fly deploy token for the **Orca Host** Fly App only, sets controller secrets, and writes initial pairing/host state.
- [x] Setup tool prints the one-time **Controller Pairing** QR code (and manual code) in the terminal and automates or guides `orca-ide auth login`, fine-grained GitHub PAT persistence (`GH_TOKEN` + `gh auth setup-git`), and initial `orca-ide pair --mobile --relay --json` via `fly ssh console`.
- [x] Go tests validate setup planning, config generation, app-scoped token handling, and CLI flow against fake Fly/command runners without requiring live Fly credentials during unit tests.

## Comments

Resolved on `feat/hosted-orca-mvp` (`73f8ef4`). `setup` `go test -count=1 ./...` and `go vet ./...` pass against fake Fly HTTP servers and fake command runners. Live Fly.io deployment awaits `flyctl` installation and setup credentials.
