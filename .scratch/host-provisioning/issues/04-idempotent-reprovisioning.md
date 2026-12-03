# 04: Idempotent re-provisioning + change detection

**What to build:** Re-running setup is idempotent. It rebuilds and redeploys the **Orca Host** image only when `toolchain` changed, and always re-injects `configuration` cheaply, with clear feedback distinguishing the two. **Host State** is preserved across a toolchain rebuild.

**Blocked by:** 03: Toolchain → image: SDKs, harnesses, and run

**Status:** ready-for-agent

- [ ] Re-running setup with an unchanged manifest does not rebuild the image.
- [ ] A `configuration`-only change re-injects configuration without rebuilding the image.
- [ ] A `toolchain` change rebuilds and redeploys while preserving **Host State** (the mounted volume).
- [ ] Setup prints clear feedback distinguishing "image rebuilt" from "configuration re-injected".
- [ ] Orchestration is tested against the existing fake Fly/command-runner seam without live Fly.io credentials.
