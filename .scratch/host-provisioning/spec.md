Status: ready-for-agent

# Host Manifest & Host Provisioning

## Problem Statement

A Hosted Orca owner has to reconstruct their coding environment by hand every time they rebuild or replace their **Orca Host**. Today the **Toolchain** is implicit — a fixed container image plus a couple of build arguments — so there is no declarative way to say "I use Go 1.27 and Flutter every time, pre-install them." Git identity, SDKs, agent harnesses, and credentials are each handled ad hoc (or not at all), and nothing pins them to a reproducible, versioned declaration.

## Solution

Introduce a versioned **Host Manifest** — a single declaration of an **Installation**'s **Toolchain**, **Configuration**, and **Credentials** — and make one-time setup a **Host Provisioning** process that consumes it: bake the **Toolchain** into the **Orca Host** container image, apply the **Configuration** to **Host State**, and leave **Credentials** declared but (for this increment) not auto-injected.

## User Stories

1. As the owner, I want to declare my **Toolchain**, **Configuration**, and **Credentials** in one versioned **Host Manifest**, so that my **Orca Host** is reproducible and I never re-specify it by hand.
2. As the owner, I want to pin an exact version for each language, so that my **Orca Host** runs the same runtimes on every rebuild.
3. As the owner, I want to declare SDKs such as Flutter and the Android SDK with their versions and components, so that mobile builds work without me installing anything on the host myself.
4. As the owner, I want to declare agent harnesses such as Claude Code and OpenCode in the manifest, so that my coding agents are pre-installed on the **Orca Host**.
5. As the owner, I want a `run` escape hatch for any toolchain piece the typed entries do not cover, so that I can install arbitrary tools without waiting for a new named installer.
6. As the owner, I want the setup tool to generate the **Orca Host** image from my manifest's **Toolchain**, so that languages, SDKs, and harnesses are baked in and available immediately on **Wake**.
7. As the owner, I want the setup tool to reject a malformed or invalid **Host Manifest** with a clear error, so that I never deploy a half-configured host.
8. As the owner, I want my **Configuration** (Git identity and dotfiles) applied to **Host State** during setup, so that commits are attributed correctly and my dotfiles are present.
9. As the owner, I want **Configuration** to be non-secret and committed in the manifest, so that my host configuration is versioned without risking secret leakage.
10. As the owner, I want to re-run setup after editing the manifest, so that changes apply idempotently without me remembering separate create/apply commands.
11. As the owner, I want re-running setup to skip the image rebuild when only **Configuration** changed, so that a small edit does not cost a full rebuild and redeploy.
12. As the owner, I want a **Toolchain** change to rebuild and redeploy the image while preserving **Host State**, so that my repositories, **Orca Workspaces**, and sessions survive a toolchain upgrade.
13. As the owner, I want reproducible builds, so that a rebuild pins the same versions and verifies downloads rather than silently drifting.
14. As the owner, I want clear feedback from setup about what changed (image rebuilt versus configuration re-injected), so that I understand what just happened.
15. As the owner, I want the existing Orca Relay sign-in, GitHub PAT setup, and initial **Orca Pairing** to keep working exactly as they do today, so that this increment does not regress current behavior.
16. As the owner, I want the manifest's **Credentials** section to be recognized as a first-class (but not yet injected) part of the declaration, so that the seam exists for a later secrets increment.
17. As a developer maintaining this repository, I want the manifest compiler to be a pure function, so that its behavior is unit-testable without Fly.io or SSH.
18. As a developer maintaining this repository, I want the manifest schema and image generation to be provider-neutral, so that the **Host Provider** seam stays clean and a future provider can reuse the manifest unchanged.

## Implementation Decisions

- **Host Manifest schema**: a versioned YAML declaration with three sections — `toolchain`, `configuration`, and `credentials`. The shape (decision-rich, kept minimal):

  ```yaml
  toolchain:
    languages:                    # via mise, version-pinned (required)
      go: "1.27.1"
      node: "22"
    sdks:                         # dedicated installers, version-pinned
      flutter: "3.44.2"
      android:
        platforms: ["35"]
        build-tools: ["35.0.0"]
    harnesses:                    # package managers
      claude-code: latest
      opencode: latest
    run:                          # escape hatch: shell run at image build
      - "curl -fsSL https://example.invalid/install | sh"
  configuration:
    git:
      name: "Sriram R"
      email: "sriram@example.invalid"
    dotfiles: "https://github.com/owner/dotfiles"
  credentials:                    # declared only; injection deferred
    - name: "GH_TOKEN"
      type: pat
  ```

- **Toolchain sub-kinds**: `languages` install via **mise** (version-pinned); `sdks` install via dedicated installers; `harnesses` install via package managers; `run` passes arbitrary shell through to the image build. Version pinning is mandatory for `languages` and `sdks`.
- **Toolchain → image**: a pure manifest compiler renders the image build steps from the `toolchain` section. Languages, SDKs, and harnesses become additional build layers on top of the existing base image (which keeps the Orca runtime, common tools such as `git`/`gh`/Node, and the pinned Orca server). The `harnesses` sub-kind replaces the current agent-CLI build argument.
- **Reproducibility**: installs pin versions and verify downloads (checksums) where the installer supports it; "latest" is discouraged and non-reproducible.
- **Configuration → Host State**: the setup tool injects Git identity into `~/.gitconfig` and dotfiles into the home directory under **Host State**, over the existing SSH control path and sourced the same way the existing environment file is. Configuration is non-secret and committed.
- **Idempotency and change detection**: re-running setup is idempotent. It rebuilds and redeploys the image only when `toolchain` changed, and always re-injects `configuration` cheaply. A toolchain change rebuilds and redeploys while preserving the mounted volume, so **Host State** survives.
- **Provider neutrality**: the manifest schema and the image-generation step contain no Fly.io-specific fields; the **Host Provider** seam is unchanged.
- **Seam**: a pure manifest compiler (parse/validate → typed manifest; render image build steps; render configuration plan) is separated from orchestration so it is unit-testable without Fly.io or SSH. Orchestration stays thin glue over the existing installer dependency-injection seam.
- **Existing bootstrap preserved**: Orca Relay sign-in, the GitHub PAT flow (`GH_TOKEN` plus `gh auth setup-git`), and initial **Orca Pairing** remain unchanged in this increment.
- **Credentials deferred**: the manifest declares `credentials` by name and type, but the setup tool does not auto-inject them yet; the existing GitHub PAT path is the only credential path in this increment.

## Testing Decisions

- **Philosophy**: test external behavior through public boundaries only; do not assert internal struct fields or private helpers unless they are part of an external contract. This matches the MVP spec's testing philosophy.
- **Primary seam — the manifest compiler**: table-driven unit tests covering parse/validate (valid and malformed manifests, mandatory version pinning, unknown keys, empty sections), image-step rendering (each `toolchain` sub-kind emits the right install steps, `run` passes through, checksum verification is emitted), and the configuration plan (Git identity and dotfiles).
- **Orchestration seam**: extend the existing installer dependency-injection seam tests (fakes for the Fly client and command runner) to cover the manifest-driven build/deploy/inject flow and the "skip rebuild when only `configuration` changed" behavior.
- **Prior art**: the existing Go table-driven tests and `httptest` patterns in the setup tool's installer, command, and config packages; the MVP spec's testing decisions.

## Out of Scope

- **Credentials/secrets injection** (personal access tokens, API keys, harness logins) — deferred to a future increment; the existing GitHub PAT path remains.
- **devcontainer Features** as a `feature` entry type — deferred; named installers plus `run` cover the first increment.
- **Boot-time (non-image) toolchain install** — toolchains are image-baked by decision.
- **Per-repository manifests** — the **Host Manifest** is per-**Installation**, not per-project.
- Changes to the **Host Provider** seam, the **Lifecycle Controller**, the host helper, or the **Lifecycle App**.
- Automatic idle detection, multi-user accounts, and additional providers (already out of scope for the MVP).

## Further Notes

- Follow `GLOSSARY.md` strictly in code symbols, UI copy, and tests; the new terms are **Host Manifest**, **Host Provisioning**, **Toolchain**, **Configuration**, and **Credentials**.
- Respect the existing ADRs (`0001`–`0004`). The language-manager and SDK-footprint facts behind the mise and image-baked decisions are recorded in `docs/research/`.
- This formalizes the currently-implicit toolchain (the fixed image plus a build argument) into a declarative, reproducible declaration.
- The deferred **Credentials** design will be a separate, future spec.
