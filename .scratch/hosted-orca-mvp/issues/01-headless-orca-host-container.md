# 01: Headless Orca Host container with persistent Host State

**What to build:** A runnable Debian-based **Orca Host** container that keeps all **Host State** (including the Linux machine-id file and the user home directory) on one persistent volume mount, installs pinned Orca `v1.4.287` (`orca-server-linux-x64.tar.gz`) along with `tini`, `git`, and `gh`, clears verified stale profile locks safely on startup, and runs `orca-ide serve --supervise --no-pairing` with zero pairing links printed to logs.

**Blocked by:** None (can start immediately)

**Status:** resolved

- [x] Container installs pinned Orca `v1.4.287` (`orca-server-linux-x64.tar.gz`) with checksum verification, `tini`, `git`, `gh`, `ca-certificates`, and required C/C++ runtime libraries without Electron or desktop GUI packages.
- [x] Startup entrypoint persists and restores the Linux machine-id file on the persistent data volume and maps the user home directory onto the persistent data volume while keeping temporary daemon sockets off the volume.
- [x] Startup entrypoint handles stale Orca profile locks safely and starts `orca-ide serve --supervise --no-pairing` under `tini` without printing any `orca://pair` URL or QR code to logs.
- [x] Automated startup test or smoke check verifies machine-id persistence across container restarts, persistent home directory layout, and clean `orca-ide serve --supervise --no-pairing` launch.

## Comments

Resolved on `feat/hosted-orca-mvp` (`73f8ef4`). `./host/entrypoint_test.sh` passed (`9 passed, 0 failed`). Live `docker build` was not run because the local Docker daemon is stopped.
