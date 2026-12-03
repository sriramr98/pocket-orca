# 04: Idempotent re-provisioning + change detection

**What to build:** Re-running setup is idempotent. It rebuilds and redeploys the **Orca Host** image only when `toolchain` changed, and always re-injects `configuration` cheaply, with clear feedback distinguishing the two. **Host State** is preserved across a toolchain rebuild.

**Blocked by:** 03: Toolchain → image: SDKs, harnesses, and run

**Status:** resolved

- [x] Re-running setup with an unchanged manifest does not rebuild the image.
- [x] A `configuration`-only change re-injects configuration without rebuilding the image.
- [x] A `toolchain` change rebuilds and redeploys while preserving **Host State** (the mounted volume).
- [x] Setup prints clear feedback distinguishing "image rebuilt" from "configuration re-injected".
- [x] Orchestration is tested against the existing fake Fly/command-runner seam without live Fly.io credentials.

## Comments

Resolved on `feat/host-provisioning`. Wired the manifest toolchain into the image build (`ToolchainPlan.RenderDockerfile`, `Manifest.ToolchainFingerprint`, `deployHostImage`, `provisionHostImage`) with the toolchain fingerprint persisted in **Host State** at `/data/home/.config/orca-host/toolchain-fingerprint`. The code-review fix-up inlined the fingerprint middle-man, collapsed the parameter data-clump, and deduplicated the `ToolchainPlan()` call.
