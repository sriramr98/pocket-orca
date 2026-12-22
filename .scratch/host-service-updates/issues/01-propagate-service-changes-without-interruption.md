# 01: Propagate Orca Host service changes without interruption

**Blocked by:** None

**Status:** needs-triage

## Problem

`provisionHostImage` in `cli/installer/deploy.go` rebuilds an existing **Orca Host** image only when the `host.yaml` `toolchain` fingerprint changes from `/data/home/.config/orca-host/toolchain-fingerprint`.

Because of this check, changes to the base **Orca Host** service (`host/helper/`, `host/Dockerfile`, `host/entrypoint.sh`, or the pinned `ORCA_VERSION`) do not roll out to existing **Installations** during `orca-host deploy`.

Rebuilding and restarting a running **Orca Host** directly interrupts active agents, terminals, and SSH sessions.

## Design options to evaluate

- Track a base service or helper fingerprint alongside `toolchain-fingerprint` in **Host State**.
- Check **Orca Host** idle state before restarting so active work does not stop mid-turn.
- Defer base **Orca Host** image rollout until the next auto-sleep stop or wake cycle.
- Add an explicit opt-in `--rebuild-host` flag for immediate rebuilds when the user chooses to interrupt.
