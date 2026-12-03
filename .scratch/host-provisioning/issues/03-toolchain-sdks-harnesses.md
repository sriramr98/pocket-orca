# 03: Toolchain → image: SDKs, harnesses, and run

**What to build:** An owner declares `toolchain.sdks` (Flutter, Android SDK with platforms and build-tools), `toolchain.harnesses` (Claude Code, OpenCode), and `run` escape-hatch steps. The setup command renders and bakes these into the **Orca Host** image, replacing the current agent-CLI build argument.

**Blocked by:** 02: Toolchain → image: languages via mise

**Status:** resolved

- [x] `toolchain.sdks` (Flutter and Android SDK with platforms/build-tools) render to dedicated installer steps with pinned versions.
- [x] `toolchain.harnesses` render to package-manager install steps, replacing the current agent-CLI build argument.
- [x] `toolchain.run` steps pass through verbatim into the image build.
- [x] The built **Orca Host** image contains the declared SDKs and harnesses.
- [x] SDK and harness rendering is pure and unit-tested without Fly.io or SSH.

## Comments

Resolved on `feat/host-provisioning`. Added `Toolchain.SDKs` (Flutter + Android), `Toolchain.Harnesses`, and `Toolchain.Run` with pure renderers. The code-review fix-up added Flutter `.sha256sum` verification, installed the Android command-line tools before `sdkmanager`, removed the hardcoded `AGENT_CLI_PACKAGES` default from `host/Dockerfile`, and consolidated the harness name→package mapping into one table.
