# 01: Host Manifest → Configuration injection

**What to build:** An owner writes a `host.yaml` declaring a `configuration` section (Git identity name and email, optional dotfiles). The setup command parses and validates the manifest against the manifest schema and applies the non-secret **Configuration** to **Host State** — writing Git identity into the host's Git config and placing dotfiles — so a configuration-only manifest works end to end without any image build.

**Blocked by:** None (can start immediately)

**Status:** ready-for-agent

- [ ] A `host.yaml` with only a `configuration` section parses into a typed manifest and validates (rejects unknown keys, missing required fields, and malformed values with clear errors).
- [ ] Setup applies Git identity (name and email) to **Host State** and fetches/places dotfiles when declared.
- [ ] The manifest is versioned and rejects a missing or unsupported version.
- [ ] Manifest parsing, validation, and configuration-plan rendering are pure and unit-tested without Fly.io or SSH.
- [ ] The existing Orca Relay, GitHub PAT, and **Orca Pairing** bootstrap behavior is unchanged.
