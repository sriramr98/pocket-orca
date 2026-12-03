# 02: Toolchain → image: languages via mise

**What to build:** An owner declares `toolchain.languages` with pinned versions (for example `go: "1.27.1"`). The setup command renders image build steps that install those languages via **mise** with version pinning and download verification, and builds and deploys the **Orca Host** image with them baked in.

**Blocked by:** 01: Host Manifest → Configuration injection

**Status:** resolved

- [x] `toolchain.languages` entries render to **mise** install steps with their pinned versions.
- [x] Rendered steps verify downloads (checksums) where the installer supports it.
- [x] The generated image build installs the declared languages, which are available in the built **Orca Host** image.
- [x] A language without a pinned version is rejected.
- [x] Rendering is pure and unit-tested without Fly.io or SSH.

## Comments

Resolved on `feat/host-provisioning`. Extended `setup/manifest` with `Toolchain.Languages`, `ToolchainPlan`, and a deterministic mise renderer (`mise install <lang>@<ver>` / `mise lock` / `mise install --locked`). The mise comment was corrected during the code-review fix-up to note that `mise lock` pins versions (not checksums).
