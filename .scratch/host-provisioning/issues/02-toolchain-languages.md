# 02: Toolchain → image: languages via mise

**What to build:** An owner declares `toolchain.languages` with pinned versions (for example `go: "1.27.1"`). The setup command renders image build steps that install those languages via **mise** with version pinning and download verification, and builds and deploys the **Orca Host** image with them baked in.

**Blocked by:** 01: Host Manifest → Configuration injection

**Status:** ready-for-agent

- [ ] `toolchain.languages` entries render to **mise** install steps with their pinned versions.
- [ ] Rendered steps verify downloads (checksums) where the installer supports it.
- [ ] The generated image build installs the declared languages, which are available in the built **Orca Host** image.
- [ ] A language without a pinned version is rejected.
- [ ] Rendering is pure and unit-tested without Fly.io or SSH.
