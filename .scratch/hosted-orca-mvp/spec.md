Status: ready-for-agent

# Hosted Orca MVP

## Problem Statement

As a solo developer working away from my desk, I want to run coding agents and **Orca Workspaces** on a persistent remote **Orca Host** and control them from my phone or laptop. My laptop must not stay powered on while agents work. I need a simple way to turn the **Orca Host** on when I work, turn it off when I finish so I do not pay for idle compute, keep my repositories and sessions intact, and recover from a broken host without losing my work.

## Solution

Build a single-user Hosted Orca **Installation** on Fly.io in the Singapore (`sin`) region with four parts:
1. A persistent headless **Orca Host** container that stores all **Host State** on an encrypted Fly Volume and connects outbound through Orca Relay (or Tailscale).
2. A scale-to-zero Go **Lifecycle Controller** behind a provider-neutral **Host Provider** interface that manages the **Orca Host** through the Fly.io Machines API.
3. A small Flutter **Lifecycle App** (installed over USB debugging) that handles **Controller Pairing**, shows **Orca Host** status, runs **Wake**, **Stop**, and manual **Host Replacement**, and sends the user to Orca Mobile for coding work.
4. A one-time Mac setup script that creates both Fly Apps, sets up **Controller Pairing**, signs the **Orca Host** in to Orca Relay, configures scoped GitHub access, and generates the initial **Orca Pairing** offer.

## User Stories

1. As the owner, I want a one-time Mac setup script to create the **Lifecycle Controller** Fly App and the **Orca Host** Fly App in `sin`, so that both apps run in separate security and scaling boundaries.
2. As the owner, I want the setup script to create a 40 GB encrypted Fly Volume for **Host State** with daily automatic snapshots, so that my repositories, **Orca Workspaces**, and tools survive **Stop**, **Wake**, and host failures.
3. As the owner, I want the setup script to create a 1 GB encrypted Fly Volume for the **Lifecycle Controller**, so that my **Controller Pairing** session and **Orca Host** identifiers survive scale-to-zero shutdowns.
4. As the owner, I want the setup script to generate an app-scoped Fly deploy token limited to the **Orca Host** Fly App and store it only on the **Lifecycle Controller**, so that neither the **Lifecycle App** nor the **Orca Host** holds broad infrastructure credentials.
5. As the owner, I want the setup script to guide me through Orca Relay login on the **Orca Host**, so that Orca Mobile reaches the **Orca Host** without opening public network ports.
6. As the owner, I want the setup script to configure a fine-grained GitHub Personal Access Token inside **Host State**, so that agents on the **Orca Host** can clone, pull, push, and open pull requests only on selected private repositories.
7. As the owner, I want the setup script to print a one-time **Controller Pairing** QR code in my terminal, so that I can pair my phone's **Lifecycle App** quickly.
8. As the owner, I want the setup script to trigger an initial **Orca Pairing** offer for Orca Mobile, so that I can pair Orca Mobile during setup and keep its authorization in **Host State**.
9. As the mobile user, I want to scan the **Controller Pairing** QR code (or paste the connection details) in the **Lifecycle App**, so that my phone connects securely to my **Lifecycle Controller**.
10. As the mobile user, I want the **Lifecycle App** to save my **Controller Pairing** session token in platform secure storage, so that I do not re-pair every time I open the app.
11. As the mobile user, I want a new **Controller Pairing** during re-setup to replace the previous **Controller Pairing** session, so that a lost or replaced phone loses access at once.
12. As the mobile user, I want to open the **Lifecycle App** and see whether my **Orca Host** is stopped, starting, started, stopping, or missing, so that I know if I can open Orca Mobile right away.
13. As the mobile user, I want the **Lifecycle Controller** to wake automatically from scale-to-zero within a few seconds when I open the **Lifecycle App**, so that I do not pay for an always-on controller.
14. As the mobile user, I want to tap **Wake** in the **Lifecycle App** to start a stopped **Orca Host**, so that I can work from anywhere without my Mac turned on.
15. As the mobile user, I want **Wake** to return immediately from the **Lifecycle Controller** and poll status from the **Lifecycle App** for up to 60 seconds, so that Fly Proxy scale-to-zero never kills a long-running request.
16. As the mobile user, I want the **Lifecycle App** to show a clear timeout or error message if **Wake** does not reach the started state within 60 seconds, so that I know when to retry or inspect the **Orca Host**.
17. As the mobile user, I want the **Lifecycle App** to tell me to switch to Orca Mobile once the **Orca Host** is started, so that I know the **Orca Host** is ready for coding work.
18. As the mobile user, I want **Wake** on an already started **Orca Host** to succeed without restarting running processes, so that an accidental tap never kills active agents.
19. As the mobile user, I want to tap **Stop** in the **Lifecycle App** to shut down the **Orca Host**, so that compute charges stop when I finish working.
20. As the mobile user, I want **Stop** to show a confirmation warning explaining that running agents and terminals will end while **Host State** stays safe, so that I do not discard active work by mistake.
21. As the mobile user, I want **Stop** on an already stopped **Orca Host** to succeed cleanly, so that repeated taps stay safe.
22. As the **Orca Host** user, I want the container to store the Linux machine-id file and the user home directory inside **Host State**, so that Orca's local credential sealing key continues to unseal Orca Relay and agent credentials after **Stop**, **Wake**, image updates, and **Host Replacement**.
23. As the **Orca Host** user, I want the **Orca Host** to run the headless Orca server with supervision and no startup pairing logs, so that one-time **Orca Pairing** codes never leak into container logs.
24. As the **Orca Host** user, I want the **Orca Host** to run a proper PID 1 process reaper, so that terminated coding agents and terminal shells do not leave zombie processes.
25. As the **Orca Host** user, I want the **Orca Host** container to pin one tested Orca release version, so that **Wake** stays fast and predictable.
26. As the mobile user, I want to view available Fly Volume snapshots in the **Lifecycle App**, so that I can verify recent backups exist before running **Host Replacement**.
27. As the mobile user, I want to trigger an on-demand **Host State** snapshot from the **Lifecycle App**, so that I can capture a clean checkpoint before risky changes.
28. As the mobile user, I want to run manual **Host Replacement** from a selected snapshot in the **Lifecycle App** when the **Orca Host** is damaged, so that a fresh Fly Machine and Fly Volume restore my **Host State**.
29. As the mobile user, I want **Host Replacement** to keep the old Fly Machine and Fly Volume until I explicitly confirm their deletion in the **Lifecycle App**, so that I never lose recovery options if the new **Orca Host** fails to start.
30. As the owner, I want **Host Replacement** and **Stop** never to run automatically on health failures or idle timers, so that active outbound agent work is never interrupted silently.
31. As the owner, I want to install the **Lifecycle App** onto my phone through USB debugging without paid store accounts, so that I can start using the MVP right away.
32. As a developer maintaining this repository, I want all Fly.io calls isolated behind a Go **Host Provider** interface, so that we can add another cloud provider later without rewriting the **Lifecycle Controller**.

## Implementation Decisions

- **Language and repository shape**: Build the **Lifecycle Controller** and Mac setup tool in Go, the **Orca Host** as a Debian-based container image, and the **Lifecycle App** in Flutter.
- **Two separate Fly Apps in `sin`**: Deploy the **Lifecycle Controller** and the **Orca Host** as distinct Fly Apps in Singapore (`sin`). The **Lifecycle Controller** uses `shared-cpu-1x` (256 MB RAM) with a 1 GB Fly Volume, HTTPS-only public service, and scale-to-zero (`auto_stop_machines = "stop"`, `auto_start_machines = true`, `min_machines_running = 0`). The **Orca Host** uses `shared-cpu-2x` (4 GB RAM) with a 40 GB Fly Volume (daily automatic snapshots enabled) and no public IP or exposed services.
- **Provider-neutral Host Provider seam**: Define a Go `HostProvider` interface inside the **Lifecycle Controller** covering `Status`, `Wake`, `Stop`, `ListSnapshots`, `CreateSnapshot`, `ReplaceHost`, and `ConfirmDeleteReplaced`. Implement a Fly.io adapter backed by the Fly.io Machines API (`api.machines.dev`) using an app-scoped deploy token restricted to the **Orca Host** Fly App. Keep all Fly-specific types and retry logic inside that adapter.
- **Fly API-only Lifecycle Controller**: In the MVP, the **Lifecycle Controller** talks only to the Fly.io Machines API and stores its single active **Controller Pairing** session hash plus **Orca Host** machine, volume, and pending-cleanup IDs on its 1 GB Fly Volume. Do not add a private HTTP helper inside the **Orca Host** in the MVP.
- **Synchronous controller handlers**: Every HTTP endpoint on the **Lifecycle Controller** (`POST /pair`, `GET /status`, `POST /wake`, `POST /stop`, `GET /snapshots`, `POST /snapshots`, `POST /replace`, `DELETE /replace/old`) performs its Fly Machines API step synchronously and returns immediately, rather than launching background goroutines after returning an HTTP response (because Fly Proxy autostop ignores background work). The **Lifecycle App** polls `GET /status` every 2–3 seconds during **Wake** (up to 60 seconds) and during snapshot restoration.
- **Single-device Controller Pairing auth**: Setup generates a random one-time pairing secret stored hashed on the **Lifecycle Controller** and printed as a QR payload (controller URL + pairing code). Exchanging that code via `POST /pair` issues a bearer session token, invalidates the one-time pairing code, replaces any prior device session, and stores the session hash in controller state. Every other controller endpoint requires `Authorization: Bearer <token>`.
- **Orca Host container and Host State layout**: Install `tini` as PID 1, `git`, `gh`, standard build tools, agent CLIs, and the pinned Linux server archive (`orca-server-linux-x64.tar.gz` for Orca `v1.4.287`). Mount the 40 GB Fly Volume as the persistent data root and place the user home directory inside it (capturing Orca config, host identity, `orca-devices.json`, sealed Relay session, `.orca` secret store, **Orca Workspaces**, and agent provider state). Keep temporary daemon socket directories off the volume.
- **Persistent machine-id**: On container startup, initialize or copy the persisted machine-id from the Fly Volume into the OS machine-id location before launching Orca, so Orca's headless secret store unseals `account-session.json.enc` across **Stop**, **Wake**, image updates, and snapshot-based **Host Replacement**.
- **Orca runtime startup**: Run `orca-ide serve --supervise --no-pairing` under `tini`, clearing any stale profile lock left by an unclean shutdown only after confirming no live process holds it. Never print startup pairing URLs to container logs.
- **GitHub scoped access**: During Mac setup, configure `GH_TOKEN` (from a fine-grained Personal Access Token scoped to selected repositories with `Contents` and `Pull requests` read/write) persisted in **Host State** alongside `gh auth setup-git`.
- **Two-step Host Replacement**: Calling `POST /replace` validates the target snapshot, restores a new Fly Volume in `sin` with matching **Orca Host** compute hints, waits or polls until the volume reaches `created`, creates a replacement Fly Machine mounted to that new volume, updates controller state to point at the new Machine and volume, and records the previous Machine ID and volume ID as pending cleanup. Calling `DELETE /replace/old` destroys the previous Machine and volume only when the user confirms from the **Lifecycle App**.
- **Flutter Lifecycle App**: Use `flutter_secure_storage` (with Android Auto Backup disabled) for the **Controller Pairing** bearer token and controller URL, `mobile_scanner` for scanning the **Controller Pairing** QR code (plus manual paste fallback), and HTTP calls against the **Lifecycle Controller** API. Display one status/action view with **Wake**, **Stop** (with warning modal), **Host Replacement** (snapshot list, create snapshot, replace, and confirm-delete old host), and a clear reminder to open Orca Mobile when ready.

## Testing Decisions

- **Testing philosophy**: Test external behavior through public boundaries only. Do not assert internal struct fields, private helper calls, or exact internal SQL/JSON storage layouts unless they are part of an external API contract.
- **Primary seam — Go Lifecycle Controller + `HostProvider`**:
  - Test the **Lifecycle Controller** HTTP router end-to-end against one in-memory fake `HostProvider` and a temporary state directory. Verify **Controller Pairing** single-use exchange, previous-session revocation, unauthorized request rejection, idempotent **Wake** and **Stop**, synchronous error mapping, and two-step **Host Replacement** state transitions (including keeping old resources until explicit cleanup).
  - Test the Fly.io `HostProvider` adapter against a local `httptest.Server` simulating Fly.io Machines API endpoints (`apps`, `machines`, `volumes`, `snapshots`), verifying request payloads, optimistic version handling on updates, and error propagation.
- **Secondary seam — Flutter Lifecycle App**:
  - Write Flutter widget tests against one fake **Lifecycle Controller** HTTP client and fake secure storage. Verify QR/manual **Controller Pairing** persistence, **Wake** polling up to ready and 60-second timeout, **Stop** confirmation warning dialog, and two-step **Host Replacement** flow.
- **Container entrypoint check**:
  - Run a container startup check verifying machine-id persistence on the mounted volume, expected `$HOME` state path creation, and `orca-ide serve --supervise --no-pairing` invocation with zero pairing output in logs.
- **Prior art**: This is a greenfield repository with no existing tests; these suites establish the initial test patterns for Go (`testing` + `httptest`) and Flutter (`flutter_test`).

## Out of Scope

- Automatic idle detection, auto-pause, warm memory suspend/resume for the **Orca Host**, or automatic **Host Replacement**.
- Multi-user accounts, multi-device **Lifecycle App** management, or multi-region deployments outside `sin`.
- General-purpose interactive installer CLI polish, automatic Orca self-updates on **Wake**, or open-source distribution packaging (App Store, TestFlight, Google Play).
- A private HTTP helper inside the **Orca Host** for mobile-only **Orca Pairing** or `orca-ide status --json` inspection (deferred to a follow-up increment).
- Built-in code editor, terminal, repository browser, or agent chat inside the **Lifecycle App**.
- Additional **Host Provider** implementations beyond Fly.io (EC2, Railway, etc.).

## Further Notes

- Follow [GLOSSARY.md](../../GLOSSARY.md) strictly in code symbols, UI copy, and tests.
- Respect [ADR 0001](../../docs/adr/0001-provider-neutral-host-lifecycle.md), [ADR 0002](../../docs/adr/0002-separate-lifecycle-app-from-orca-mobile.md), [ADR 0003](../../docs/adr/0003-separate-fly-apps-and-api-only-controller.md), and [ADR 0004](../../docs/adr/0004-persist-machine-id-in-host-state.md).
- Verified platform facts and documentation gaps live in [fly-reference.md](../../docs/research/fly-reference.md), [orca-linux.md](../../docs/research/orca-linux.md), [flutter-distribution.md](../../docs/research/flutter-distribution.md), and [github-auth.md](../../docs/research/github-auth.md).
