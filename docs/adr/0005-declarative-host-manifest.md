# Declarative Host Manifest with image-baked Toolchain

Hosted Orca needs each single-user **Installation** to have a reproducible, versioned coding environment rather than an implicit fixed container image. We introduce a versioned **Host Manifest** (`toolchain` / `configuration` / `credentials`) consumed by **Host Provisioning**: the **Toolchain** is baked into the **Orca Host** image, the non-secret **Configuration** is applied to **Host State**, and **Credentials** are declared but not yet injected.

## Considered Options

- **devcontainer.json + Features**: rich install grammar, but no secret store and no persistent-host model; we borrow only the "named self-contained install unit" idea.
- **asdf**: already used by this repo's own `.tool-versions`; rejected in favor of **mise** (single binary, faster) which stays asdf-compatible.
- **Boot-time (non-image) install**: rejected because large toolchains (Android SDK, Flutter) make **Wake** slow and non-reproducible.
- **Prebuilt image catalog**: rejected as too coarse compared with a declarative manifest.

## Consequences

A **Toolchain** change means rebuild + redeploy (image) while preserving the mounted volume, so **Host State** survives. **Credentials** remain an open design item (the existing GitHub PAT path is unchanged), and the manifest stays provider-neutral, leaving the **Host Provider** seam untouched.
