# 03: Toolchain → image: SDKs, harnesses, and run

**What to build:** An owner declares `toolchain.sdks` (Flutter, Android SDK with platforms and build-tools), `toolchain.harnesses` (Claude Code, OpenCode), and `run` escape-hatch steps. The setup command renders and bakes these into the **Orca Host** image, replacing the current agent-CLI build argument.

**Blocked by:** 02: Toolchain → image: languages via mise

**Status:** ready-for-agent

- [ ] `toolchain.sdks` (Flutter and Android SDK with platforms/build-tools) render to dedicated installer steps with pinned versions.
- [ ] `toolchain.harnesses` render to package-manager install steps, replacing the current agent-CLI build argument.
- [ ] `toolchain.run` steps pass through verbatim into the image build.
- [ ] The built **Orca Host** image contains the declared SDKs and harnesses.
- [ ] SDK and harness rendering is pure and unit-tested without Fly.io or SSH.
