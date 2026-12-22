# Host Manifest Reference (`host.yaml`)

The **Host Manifest** (`host.yaml`) declares the **Toolchain**, **Configuration**, and **Credentials** for one Hosted Orca **Installation**. Creating a new **Installation** with `orca-host deploy` requires `host.yaml` (run `orca-host init` first, pass `--manifest <path>`, or place `host.yaml` in your working folder).

`orca-host` validates `host.yaml` strictly and rejects unknown fields.

## Overview and Lifecycle

Each section maps to a different step during `orca-host deploy`:

| Section | Where it runs | When it updates |
| --- | --- | --- |
| `toolchain` | Baked into the **Orca Host** container image during `fly deploy` | Rebuilds only on first deploy or when the SHA-256 fingerprint of `toolchain` changes (`toolchain-fingerprint` in **Host State**) |
| `configuration` | Runs over SSH against **Host State** (`/data/home`) | Applied on every `deploy` without rebuilding the image |
| `credentials` | Reads local secret files on your computer and syncs them | Sets Fly secrets and writes `/data/home/.config/orca-host/env` (mode `0600`) |

The base **Orca Host** image (`debian:bookworm-slim`) already includes:
- `git`, `gh` (GitHub CLI), `curl`, `build-essential`
- `nodejs`, `npm`, `tini`
- `orca-ide` and `orca-host-helper`

When `toolchain` declares any step, `orca-host` installs `mise` (`MISE_DATA_DIR=/opt/mise`) and runs your steps as `RUN` instructions on top of the base image while preserving `/data` (**Host State**).

---

## Complete Property Reference

| Property | Type | Required | Triggers Rebuild | Description |
| --- | --- | --- | --- | --- |
| `version` | string | Yes | No | Must be `"1"` (quoted string) |
| `toolchain` | object | No | Yes | Container image build steps |
| `toolchain.languages` | map | No | Yes | `mise` tool names mapped to pinned versions |
| `toolchain.sdks.flutter` | string | No | Yes | Pinned stable Linux Flutter version |
| `toolchain.sdks.android.platforms` | list of strings | No* | Yes | Android API levels (for example `"35"`) |
| `toolchain.sdks.android.build-tools` | list of strings | No* | Yes | Android build-tools versions (for example `"35.0.0"`) |
| `toolchain.harnesses` | map | No | Yes | Agent harnesses (`claude-code` or `opencode`) mapped to version or `latest` |
| `toolchain.run` | list of strings | No | Yes | Shell commands executed as `RUN` steps at image build |
| `configuration` | object | No | No | Non-secret settings applied to **Host State** |
| `configuration.git.name` | string | Yes if `configuration` is set | No | Global Git `user.name` |
| `configuration.git.email` | string | Yes if `configuration` is set | No | Global Git `user.email` |
| `configuration.dotfiles` | string | No | No | `http://` or `https://` Git URL cloned once to `$HOME/.dotfiles` |
| `configuration.auto-sleep-minutes` | integer | No | No | Idle minutes before the **Orca Host** stops (`15` by default, `0` to disable) |
| `credentials[].name` | string | Yes if entry exists | No | Environment variable name (POSIX identifier for `pat`, `api-key`, or when `path` is set) |
| `credentials[].type` | string | Yes if entry exists | No | One of `"pat"`, `"api-key"`, or `"login"` |
| `credentials[].path` | string | No | No | Local secret file path read during `deploy` (supports `~/`) |

\* When `toolchain.sdks.android` is present, you must specify at least one entry in `platforms` or `build-tools`.

---

## Detailed Section Guide

### `version`
- **Type**: string (required)
- **Allowed value**: `"1"`
- Always quote the value (`"1"`), because unquoted `1` is parsed as an integer or fails schema validation.

### `toolchain.languages`
- **Type**: map of `string -> string`
- **Behavior**: Keys are `mise` plugin names and values are pinned version strings. Empty keys and empty versions fail validation.
- Keys are sorted alphabetically so the generated Dockerfile stays deterministic.
- During image build, `orca-host` runs:
  1. `mise install <lang>@<version>` for each entry
  2. `mise lock`
  3. `mise install --locked`
- **Quoting rule**: Always quote version strings such as `"22"` or `"3.12"` so YAML does not treat `"3.10"` as `"3.1"`.
- **Common `mise` names**: `go`, `node`, `python`, `rust`, `ruby`, `java`, `bun`, `deno`.

### `toolchain.sdks.flutter`
- **Type**: string
- **Behavior**: Downloads `flutter_linux_<version>-stable.tar.xz` and its `.sha256sum` file from Google's Flutter release bucket, verifies the checksum, extracts to `/opt/flutter`, and links `/usr/local/bin/flutter`.
- **Example**: `flutter: "3.44.2"`

### `toolchain.sdks.android`
- **Type**: object with `platforms` and `build-tools`
- **Behavior**: Installs `unzip` and `default-jre-headless` via `apt-get`, downloads Android command-line tools to `/opt/android-sdk/cmdline-tools/latest`, accepts licenses, and installs:
  - `platforms;android-<p>` for each item in `platforms`
  - `build-tools;<b>` for each item in `build-tools`
- At least one non-empty entry in `platforms` or `build-tools` is required when `android:` is present.

### `toolchain.harnesses`
- **Type**: map of `string -> string`
- **Allowed keys**: Only `claude-code` and `opencode` are accepted today:
  - `claude-code` installs `@anthropic-ai/claude-code` via `npm install -g --no-audit --no-fund`
  - `opencode` installs `opencode-ai` via `npm install -g --no-audit --no-fund`
- **Values**: A pinned npm version (for example `"1.0.0"`) or `"latest"`. Empty versions and unknown harness names fail validation.

### `toolchain.run`
- **Type**: list of non-empty strings
- **Behavior**: Runs each shell command as a separate Dockerfile `RUN` instruction after `languages`, `sdks`, and `harnesses`.
- Because these run as image build steps, quote commands safely and avoid referencing files outside the build context.

### `configuration`
- **Type**: object (`git` required when `configuration` is present; `dotfiles` optional)
- **Behavior**:
  - `configuration.git.name` (non-empty string) sets `git config --global user.name` in **Host State**.
  - `configuration.git.email` (valid email with one `@`, no whitespace) sets `git config --global user.email` in **Host State**.
  - `configuration.dotfiles` (optional `http://` or `https://` URL) runs `[ -d "$HOME/.dotfiles" ] || git clone <url> "$HOME/.dotfiles"`. Existing `$HOME/.dotfiles` directories are not overwritten.
  - `configuration.auto-sleep-minutes` (optional integer `>= 0`) sets `ORCA_AUTO_SLEEP_MINUTES` on the **Orca Host**. The default is `15` minutes. Set `0` to disable auto-sleep.

### `credentials`
- **Type**: list of credential objects (`name`, `type`, optional `path`)
- **Fields**:
  - `name`: Required string. When `type` is `"pat"` or `"api-key"`, or when `path` is set, `name` must match `^[A-Za-z_][A-Za-z0-9_]*$` so it works as an environment variable name.
  - `type`: Required string; must be `"pat"`, `"api-key"`, or `"login"`.
  - `path`: Optional path on your local machine (leading `~/` expands to your home directory). `orca-host init` and `orca-host deploy` write secret files under `~/.config/hosted-orca/secrets/` with `0600` permissions.
- **Behavior during `deploy`**:
  - When `path` is **set** and the file exists: `orca-host deploy` reads the trimmed file value, imports the variable into Fly secrets on `<name>-host`, writes it into `/data/home/.config/orca-host/env` (mode `0600`), and runs `gh auth setup-git` if `GH_TOKEN` is set.
  - When `path` is **set** and the file is missing or empty: `orca-host deploy` prompts you for the value, saves it to `path` (mode `0600`), and syncs it to `<name>-host` (or fails when `--skip-host-bootstrap` is set or input is empty).
  - When `path` is **omitted** for a `"pat"` or `"api-key"` entry: `orca-host deploy` prompts you for the value, saves it under `~/.config/hosted-orca/secrets/` (mode `0600`), and updates `host.yaml` to set `path` so future deploys reuse the file without prompting.
  - On a first deploy without `GH_TOKEN` in `host.yaml`: if you enter a GitHub PAT (or pass `--github-pat`), `orca-host deploy` saves it to `~/.config/hosted-orca/secrets/gh-token` (mode `0600`) and links it in `host.yaml`. Future deploys on an existing **Orca Host** do not prompt for `GH_TOKEN`.

---

## Examples

### Minimal (generated by `orca-host init`)

```yaml
version: "1"

toolchain:
  harnesses:
    claude-code: latest

configuration:
  git:
    name: "Ada Lovelace"
    email: "ada@example.com"

credentials:
  - name: "ANTHROPIC_API_KEY"
    type: "api-key"
    path: "~/.config/hosted-orca/secrets/anthropic-api-key"
  - name: "GH_TOKEN"
    type: "pat"
    path: "~/.config/hosted-orca/secrets/gh-token"
```

### Full-Stack / Backend

```yaml
version: "1"

toolchain:
  languages:
    go: "1.27.1"
    node: "22"
    python: "3.12"
  harnesses:
    claude-code: latest
    opencode: latest
  run:
    - "npm install -g pnpm@10"

configuration:
  git:
    name: "Ada Lovelace"
    email: "ada@example.com"
  dotfiles: "https://github.com/ada/dotfiles"
```

### Mobile (Flutter + Android SDK)

```yaml
version: "1"

toolchain:
  languages:
    node: "22"
  sdks:
    flutter: "3.44.2"
    android:
      platforms: ["35"]
      build-tools: ["35.0.0"]
  harnesses:
    claude-code: latest

configuration:
  git:
    name: "Ada Lovelace"
    email: "ada@example.com"
```

---

## Common Validation Errors

- **Unknown field**: Typo in a key name (for example `language:` instead of `languages:`) fails immediately because parsing rejects unknown keys.
- **Unquoted version numbers**: Writing `node: 22` or `version: 1` can parse as a number or lose trailing zeros (such as `3.10` becoming `3.1`); always quote versions.
- **`configuration` without `git`**: If `configuration:` is present, both `configuration.git.name` and `configuration.git.email` are required.
- **Invalid `toolchain.harnesses` key**: Only `claude-code` and `opencode` are valid keys under `harnesses`.
- **Missing or empty secret file**: If `credentials[].path` points to a missing or empty file, `orca-host deploy` stops with a clear error before modifying Fly apps.
