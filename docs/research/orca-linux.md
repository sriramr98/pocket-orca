# Orca Linux Provisioning and Headless Server Behavior

This document records verified facts for running Orca on a containerized Linux **Orca Host**.

This document separates three source tiers:
1. Official Linux documentation on `orca.dev/docs`.
2. Official Linux release artifacts from `github.com/stablyai/orca/releases` (`v1.4.287`, published `2026-12-02T11:08:56Z`).
3. Local macOS CLI inspection from `/Applications/Orca.app/Contents/Resources/bin/orca` (`v1.4.287`). Do not assume macOS CLI behavior matches Linux unless an official Linux doc or Linux release artifact confirms it.

---

## 1. Container-Compatible Install Path for Linux (x86_64 Debian / Ubuntu)

### Official Docs (`orca.dev/docs`)
- `https://orca.dev/docs/install` lists three Linux desktop packages: **AppImage**, **`.deb`**, and **`.rpm`**.
- `https://orca.dev/docs/install` states:
  - Choose the **AppImage** if Orca must update itself.
  - The **`.deb`** and **`.rpm`** packages report updates and print the package-manager command to install them. You must quit Orca before you run that command.
  - The Linux CLI executable name is **`orca-ide`** so it does not conflict with the GNOME Orca screen reader.
- `https://orca.dev/docs/remote-servers` states that `orca serve` runs on Orca's own Node server (**`orcad`**) by default.
- Official `orca.dev/docs` does **not** publish a container image, a Linux tarball install guide, a `curl | sh` install script, or an apt package list for headless Debian/Ubuntu containers.

### Official GitHub Release Artifacts (`v1.4.287`)
`https://api.github.com/repos/stablyai/orca/releases/latest` (`v1.4.287`) publishes four x86_64 Linux assets:
1. `orca-server-linux-x64.tar.gz` (`67,117,596` bytes) — server-only Linux x64 archive.
2. `orca-ide_1.4.287_amd64.deb` (`195,821,620` bytes) — Debian desktop package.
3. `orca-linux.AppImage` (`273,838,584` bytes) — portable desktop AppImage.
4. `orca-ide-1.4.287.x86_64.rpm` (`169,518,213` bytes) — RPM desktop package.

Inside `orca-server-linux-x64.tar.gz` (`orca-server-1.4.287-linux-x64/`):
- `bin/orca-ide` is a POSIX shell wrapper that sets `ELECTRON_RUN_AS_NODE=1` and runs the bundled Node.js `24.22.3` binary (`runtimes/node-a7ec1b37e6ff9d187e4198c5b6df9a4eb1c74dd31804fb3bac55cc4ceca1ac01/bin/node`) against `orcad/out/cli/index.js`.
- The archive includes `orcad/orcad.js`, `orcad/orcad-server.js`, `orcad/daemon-entry.js`, `orcad/out/cli/index.js`, `orcad/out/mobile-web/`, `orcad/ripgrep/linux-x64/rg`, `orcad/bin/orca-provider-exec`, `orcad/node_modules/node-pty/build/Release/pty.node`, `orcad/node_modules/node-pty/build/Release/journal-file-lock`, and `orcad/node_modules/@parcel/watcher/watcher.node`.
- The archive does **not** include Electron, Chromium, or the desktop browser renderer (`web-index.html`).

### Runtime Dependencies for Headless `orca-ide serve`
Inspecting the ELF binaries inside `orca-server-linux-x64.tar.gz` (`v1.4.287`) shows:
- `runtimes/.../bin/node`: requires `libc.so.6` (`GLIBC_2.28` maximum), `libdl.so.2`, `libgcc_s.so.1`, `libm.so.6`, `libpthread.so.0`, and `libstdc++.so.6` (`GLIBCXX_3.4.21` maximum).
- `orcad/node_modules/node-pty/build/Release/pty.node`: requires `libc.so.6` (`GLIBC_2.28` maximum), `libgcc_s.so.1`, `libpthread.so.0`, `libstdc++.so.6` (`GLIBCXX_3.4.22` maximum), and `libutil.so.1`.
- `orcad/node_modules/@parcel/watcher/watcher.node`: requires `libc.so.6` (`GLIBC_2.14`), `libgcc_s.so.1`, `libm.so.6`, `libpthread.so.0`, `libstdc++.so.6` (`GLIBCXX_3.4.22`).
- `orcad/bin/orca-provider-exec` and `journal-file-lock`: require `libc.so.6` only (`GLIBC_2.17` / `GLIBC_2.7`).
- `orcad/ripgrep/linux-x64/rg`: statically linked (no shared library dependencies).

Implications for Debian/Ubuntu x86_64 containers:
- **`orca-server-linux-x64.tar.gz`** needs `glibc >= 2.28` (Debian 10+ / Ubuntu 20.04+), `libstdc++6`, `libgcc-s1`, `ca-certificates`, `git` (for **Orca Workspaces** / worktrees; `https://orca.dev/docs/ways-to-run` notes `git` is required for repo worktrees), and any agent CLIs you install (`https://orca.dev/docs/remote-servers`). It does **not** need `libfuse2`, `Xvfb`, GTK, or X11/Wayland libraries because it runs on `orcad` (Node.js) rather than Electron.
- **`orca-linux.AppImage`** and **`orca-ide_*.deb`** bundle Electron. In a container, `AppImage` requires FUSE (`libfuse2`) or extraction (`--appimage-extract`), and Electron binaries require GTK/X11/NSS/shared-memory runtime libraries. `orca.dev/docs` does not list exact `apt` packages for Electron on headless Linux.
- **Gap**: `orca.dev/docs/install` does not document `orca-server-linux-x64.tar.gz` directly for standalone server installs, so you must pull its release URL from GitHub Releases and verify its checksum. Also note that `orca-server-linux-x64.tar.gz` has no built-in desktop web client (`web-index.html`); **Orca Clients** connect via the Orca desktop app or Orca Mobile, unless `--web-client-root` is supplied from a desktop build.

---

## 2. Process Supervision, PID 1 Safety, and Health Checking

### `orca serve` Flags
From `https://orca.dev/docs/remote-servers`, `https://orca.dev/docs/cli/reference`, and `orcad/out/cli/index.js` (`v1.4.287`), plus local macOS CLI `/Applications/Orca.app/Contents/Resources/bin/orca serve --help`:
- `--port <port>`: Bind a specific TCP port. Without `--port`, `orca serve` uses `6768` and picks another port if `6768` is in use. With `--port`, `orca serve` exits with an error if the port is unavailable.
- `--bind <ip>`: Listen on a literal IP such as `127.0.0.1`, a Tailscale IP, or `0.0.0.0`.
- `--pairing-address <host>`: Advertise a reachable LAN IP, Tailscale IP, hostname, or `wss://` endpoint in pairing links.
- `--allow-public` / `--refuse-public`: Allow or block connections from public IP addresses.
- `--mobile-pairing`: Print a mobile-scoped QR code and pairing link. Cannot combine with `--no-pairing`; requires no `--bind` or `--bind 0.0.0.0` (verified in Linux `orcad/out/cli/index.js`).
- `--no-pairing`: Start without generating or printing an initial pairing offer.
- `--grant-desktop-control`: Allow paired desktop/CLI clients to control the host desktop (`orca computer`).
- `--supervise`: Supervisor mode for service managers (`systemd`, `launchd`, or containers).
- `--reclaim-stale-lock [--data-root <dir>] [--yes]`: Check and optionally clear a stale profile lock left on a shared home directory after a reboot (`Linux only`, documented in local `orca serve --help`).
- `--project-root <path>` and `--recipe-json`: Used by per-workspace VM recipes.
- `--json`: Emit machine-readable JSON.
- `--force`: Force startup or worktree/lock actions where supported.

### PID 1 and Process Supervision
From `https://orca.dev/docs/remote-servers`, `https://orca.dev/docs/cli/reference`, and `orca-server-linux-x64.tar.gz`:
- `https://orca.dev/docs/remote-servers` states: *"Use `orca serve --supervise` directly when another service manager or a container already restarts the process."*
- `orca serve --supervise` restarts `orcad` with growing delays when it stops, waits if another Orca serves the profile, and refuses to start without its terminal daemon (`daemon-entry.js`). After 6 failures in 15 minutes, it gives up and exits with code `0` so the outer service manager stops restarting it (local `orca serve --help`).
- In `orcad/orcad.js` and `orcad/orcad-server.js` (`v1.4.287`), the server traps `SIGINT` and `SIGTERM` for graceful shutdown and ignores `SIGHUP`.
- **PID 1 caution**: `orcad` spawns a terminal daemon (`daemon-entry.js`) and detached agent/terminal child processes. Neither `orca.dev/docs` nor the `orcad` source documents a generic PID 1 zombie-reaping loop inside `orca-ide`. Run `tini` or `dumb-init` as PID 1 (or supervise `orca-ide serve --supervise --no-pairing` under a process supervisor such as `s6` or `supervisord`) so zombie processes from terminated agents and shells are reaped cleanly.
- **Unhealthy host rule**: `orca serve --supervise` can exit `0` after 6 failures in 15 minutes (`orca serve --help`). Under a container supervisor that treats exit `0` as clean stop, the container will halt instead of triggering **Host Replacement**, matching `GLOSSARY.md`.
- **Stale lock risk**: `orca serve` exits with code `3` if another Orca holds the profile lock or if the lock cannot be verified as dead (`orca serve --help`). On container restart after an unclean **Stop**, check whether `--reclaim-stale-lock --yes` is needed if hostname or boot ID changed.

### Health Checking
- **No `/health` HTTP endpoint**: Inspecting `orcad/orcad-server.js` (`v1.4.287`) shows that the HTTP server on `--port` (default `6768`) serves only `WebSocket` upgrades and (when `--web-client-root` is set) `/web-index.html`, `/assets/*`, `/cmaps/*`, `/standard_fonts/*`, and `/wasm/*`. All other HTTP paths return `404` (`Z9o` handler). Note that `orca-server-linux-x64.tar.gz` does not set `--web-client-root`, so HTTP `GET /` also returns `404` on the server-only tarball.
- **CLI health check (`orca-ide status --json`)**: `https://orca.dev/docs/cli/reference` documents `orca status --json` (`orca-ide status --json` on Linux) to check runtime and graph readiness. Locally, the CLI reads `orca-runtime.json` inside `userDataPath` and queries the server over its Unix domain socket.
- **TCP port check**: A TCP probe on `--port` (`6768`) confirms the WebSocket listener is bound, though it does not check internal daemon readiness the way `orca-ide status --json` does.
- **Gap**: Official `orca.dev/docs` does not document an HTTP health-check endpoint for load balancers or container `HEALTHCHECK` probes. Use `orca-ide status --json` for container health checks and TCP connect on `6768` for network readiness.

---

## 3. Non-Interactive Relay Setup and Authentication

### How `orca auth login` Works on a Headless Linux Server
From local `orca auth login --help` (`v1.4.287`) and `orcad/out/cli/index.js` + `orcad/orcad-server.js` (`v1.4.287`):
- Official `orca.dev/docs` documents `orca account add` for Claude/Codex (`https://orca.dev/docs/remote-servers`, `https://orca.dev/docs/cli/reference`), and `https://orca.dev/docs/mobile` states that Orca Relay requires signing in to an Orca account. However, `orca.dev/docs` does **not** explicitly document `orca auth login` flags.
- Local macOS `orca auth login --help` and Linux `orcad/out/cli/index.js` match:
  1. Start `orca-ide serve` on the **Orca Host** first (`orca auth login` requires a running runtime on the host).
  2. Run `orca-ide auth login [--org <id|name>] [--switch] [--json]` on the **Orca Host**.
  3. The host calls Orca Cloud `POST /v1/server-sign-in/requests` and prints a verification URL (`verificationUrl`) and a short code (`userCode`) to `stderr`, then polls `/v1/server-sign-in/requests/poll`.
  4. The user opens `verificationUrl` in **any browser**, signs in, checks that the page shows `userCode`, and approves. Nothing is pasted back into the terminal.
  5. `orca-ide auth status --json` exits `0` when signed in and `1` otherwise.

### Can a Mobile-Only User Log In Without a Laptop?
- **Yes.** Because `orca-ide auth login` uses a browser-approval flow (`verificationUrl` + `userCode`) and writes credentials directly on the **Orca Host** after polling Orca Cloud, the **Lifecycle Controller** or **Lifecycle App** can surface `verificationUrl` and `userCode` to the user. The user can open `verificationUrl` in a mobile phone browser, sign in, confirm `userCode`, and approve without a laptop.
- Note: `orca-ide auth login` itself writes `verificationUrl` and `userCode` as text to `stderr` even when `--json` is passed (`cli/index.js`), and the **Lifecycle Controller** must invoke `orca-ide auth login` (or call `orcaAccount.signIn.start` / `orcaAccount.signIn.wait` over the local runtime socket) and forward the URL and code to the **Lifecycle App**.

### Relay Credential Storage and Machine-ID Coupling on Headless Linux
- **Official docs (`https://orca.dev/docs/settings`)**: Under Settings → Agents, *"On Linux, a saved credential that could not be encrypted is flagged here with a warning."*
- **Linux `orcad-server.js` (`v1.4.287`) behavior**:
  - Without a desktop D-Bus/libsecret keyring, `orcad` seals `account-session.json.enc` and integration tokens using a key file stored in `$HOME/.orca/orcad-secret-store-<sha256-prefix>.json`.
  - **Critical finding for Fly.io containers**: By default (`rAh` and `m4R` in `orcad-server.js`), `orcad` binds that key file to `/etc/machine-id` (`hostBound: true`). If `/etc/machine-id` changes across container restarts or **Host Replacement** while `$HOME/.orca` stays on the persistent volume, `orcad` reports `"its key is bound to a different machine ID"` and refuses to unseal `account-session.json.enc` and saved credentials.
  - To prevent credential lockout across container rebuilds, either persist a fixed `/etc/machine-id` (or bind-mount `/etc/machine-id` onto the Fly Volume) or set `ORCA_HEADLESS_SECRET_STORE=plaintext` (which stores credentials unencrypted on the encrypted volume and logs a protection gap warning).
- **Relay outbound network requirements**: `orca.dev/docs` does not list exact relay hostnames in a dedicated Linux firewall table; third-party/GitHub reports and `orcad-server.js` reference outbound HTTPS/WSS (`443`) to `*.onorca.dev` (including `relay.onorca.dev`, `push.onorca.dev`, and auth/cloud API endpoints) and require accurate system clock sync (`NTP`) for host-proof handshakes.

---

## 4. Initial Orca Pairing Offer Capture and Safe Display

### How Headless `orca serve` Produces and Manages Pairing Offers
From `https://orca.dev/docs/remote-servers`, `https://orca.dev/docs/mobile`, and local `orca serve --help` / `orca pair --help`:
- By default, `orca serve` prints a runtime pairing URL (`orca://pair?code=...`) to stdout at startup.
- Passing `--mobile-pairing` prints a mobile-scoped QR code and `orca://pair?code=...` link.
- Each `orca serve` startup prints a new link and retires the previous unused link (`orca serve --help`).
- An unused mobile pairing QR code expires after **10 minutes**, and once a paired **Orca Client** saves its device token, the one-time code stops working (`https://orca.dev/docs/mobile`).
- **Supervised non-TTY redaction**: In `orcad/out/cli/index.js` (`v1.4.287`), when `orca serve --supervise` runs without a TTY on stdout, the CLI automatically strips `Mobile pairing QR:`, `Pairing URL: `, and `Web client URL: ` from stdout, and replaces `pairing` in `orca_server_ready` JSON with `{available: false, reason: "hidden"}`.
- **On-demand pairing**: Passing `--no-pairing` starts `orca serve` without generating any startup pairing link (`https://orca.dev/docs/remote-servers`). You can generate a pairing offer later without restarting by running:
  - `orca-ide pair --mobile --relay --json` (for Orca Mobile over Orca Relay; requires `orca-ide auth login` first)
  - `orca-ide pair --mobile --address <host> --json` (for direct LAN/Tailscale/proxy access)
  - `orca-ide pair --json` (for a desktop/runtime **Orca Client** access link)
  - Add `--rotate` to replace an unused offer.

### Safe Capture and Display Without Leaking Permanently
- `https://orca.dev/docs/remote-servers` warns: *"The pairing URL grants access to this Orca runtime. Treat it like a password and send it only to the client you intend to pair."*
- **Recommended container pattern**:
  1. Start the **Orca Host** with `orca-ide serve --supervise --no-pairing --port 6768 ...`. This guarantees no `orca://pair?code=...` link ever appears in container stdout/stderr logs.
  2. When the authenticated **Lifecycle App** requests **Orca Pairing**, the **Lifecycle Controller** runs `orca-ide pair --mobile --relay --json` (or `orca-ide pair --json`) over the local host control path, returns the `pairingUrl` / `qr` over the authenticated controller channel in memory, and never writes it to logs or disk.
  3. After **Orca Pairing** completes (or after the 10-minute expiration), the unused code is invalid or can be rotated with `--rotate`, and existing paired grants stay revocable in `orca-devices.json`.

---

## 5. Persistent State Directories on Linux (`Host State`)

### Official Docs (`orca.dev/docs`)
- `https://orca.dev/docs/settings` mentions `~/.orca/keybindings.json`.
- `https://orca.dev/docs/bots/security` states that bot folders and chat histories stay on the host computer.
- `https://orca.dev/docs/model/session-restore` states that worktrees, tabs, splits, and persisted terminal scrollback restore across restarts, while live PTY processes die if the host reboots or powers off.
- **Gap**: Official `orca.dev/docs` does **not** provide a full directory layout reference for Linux **Host State** or document `ORCA_USER_DATA_PATH`.

### Verified Paths in Linux `orca-server-linux-x64.tar.gz` (`v1.4.287`)
Inspecting `orcad/out/cli/index.js` and `orcad/orcad-server.js` (`v1.4.287`) establishes the exact Linux paths:

1. **Orca User Data Directory (`userDataPath`)**
   - Resolution order (`Zn()` / `na()` in `cli/index.js`):
     1. `$ORCA_USER_DATA_PATH` (if set)
     2. `$XDG_CONFIG_HOME/orca` (if `XDG_CONFIG_HOME` is set)
     3. `$HOME/.config/orca` (default on Linux)
   - Note: `$HOME/.local/share/orca` is **not** used by `orcad` itself (`XDG_DATA_HOME` is only referenced for managed agent accounts such as OpenCode/Devin).
   - Contents stored inside `userDataPath`:
     - `orca-e2ee-keypair.json`: Host pairing E2EE keypair (**host identity**).
     - `host-installation.json`: Host `installationId` (**host identity**).
     - `orca-host-instance.json`: `ORCA_INSTANCE_ID` tracking marker for automatic identity rotation on cloned images.
     - `orca-devices.json`: Paired **Orca Client** authorization registry (`paired-device authorization`).
     - `orca-profile-index.json`: Profile index.
     - `profiles/<profileId>/orca-data.json` and `profiles/<profileId>/profile-state.db` (`-wal`, `-shm`, `-journal`): **Orca Workspace** metadata, project registry, tabs/splits, settings, and persisted session state.
     - `profiles/<profileId>/account-session.json.enc`: Sealed Orca Cloud / Relay account session.
     - `orca-runtime.json`: Ephemeral runtime metadata (PID, Unix socket path, local auth token) written while running.

2. **Orca Credential, Bot, and Keybinding Directory (`$HOME/.orca`)**
   - `orcadCredentialRoot()` in `orcad-server.js` resolves to `$HOME/.orca/`.
   - Stores:
     - `orcad-secret-store-<hash>.json`: Headless secret-store sealing key (bound to `/etc/machine-id` by default).
     - `$HOME/.orca/bots`: Bot files (unless overridden by non-standard `userDataPath`).
     - `$HOME/.orca/keybindings.json`: Keybinding overrides.

3. **Default Orca Workspaces Directory (`$HOME/orca/workspaces`)**
   - `U4i(homedir)` in `orcad-server.js` sets default `workspaceDir` to `$HOME/orca/workspaces`.
   - Git checkouts, worktrees, and uncommitted work created under the default directory live here.

4. **Agent Provider State (Inside `$HOME`)**
   - Provider CLIs and Orca-managed provider homes live under `$HOME` (for example `~/.claude`, `~/.codex`, `~/.local/share/opencode`, `~/.config/opencode`, and Orca-managed per-account directories).
   - Because `orca` resolves `userDataPath`, `.orca`, `orca/workspaces`, and provider configs under `$HOME`, mounting the persistent Fly Volume at `/home/orca` (or setting `HOME=/data/home` on the Fly Volume, plus persisting `/etc/machine-id` or setting `ORCA_HEADLESS_SECRET_STORE=plaintext`) captures all **Host State** in one mount.

5. **Ephemeral Runtime Sockets (Keep Off Persistent Storage)**
   - Terminal daemon sockets use `/tmp/.orca-daemon-...` (`RPl` in `orcad-server.js`). Keep `/tmp` ephemeral so stale sockets do not linger across **Stop** / **Wake**.

---

## Summary of Official Documentation Gaps

1. **No official container / tarball install guide**: `orca.dev/docs/install` lists only `AppImage`, `.deb`, and `.rpm`, and does not document `orca-server-linux-x64.tar.gz` or minimal Debian/Ubuntu `apt` dependencies.
2. **No documented HTTP health endpoint**: `orca.dev/docs` documents `orca status --json`, not an HTTP `/health` route (and `orcad-server.js` returns `404` on `/health`).
3. **No documented `orca auth login` page on `orca.dev/docs`**: The browser-approval flow is documented in the binary (`orca auth login --help`) and implemented in `orcad-server.js`, not on `orca.dev/docs`.
4. **No documented Linux state-directory manifest or `/etc/machine-id` key binding**: `orca.dev/docs` does not document `$XDG_CONFIG_HOME/orca`, `ORCA_USER_DATA_PATH`, `$HOME/.orca/orcad-secret-store-*.json`, `ORCA_HEADLESS_SECRET_STORE`, or `/etc/machine-id` binding across container rebuilds.
