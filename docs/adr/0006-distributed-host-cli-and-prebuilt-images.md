# Distributed Host CLI and Pre-Built Images

The **Host CLI** (`orca-host`) replaces the repo-local `setup` command as the single tool for creating and managing **Installations**. Each **Installation** uses one name (`<name>`, or `orca-<6-hex>` by default) to derive `<name>-controller` and `<name>-host`, saves its settings in `~/.config/hosted-orca/config.json`, and deploys pre-built container images from a registry with a thin `Dockerfile` layer only when the **Host Manifest** defines a **Toolchain**.

## Considered Options

- **Repo-local setup with from-scratch Docker builds**: Rejected because users had to clone the repository, pass both Fly App names on every run, and rebuild Debian and Orca from source.
- **Embed source files inside the CLI binary**: Rejected because pre-built base images make deploys faster and avoid shipping full server source code inside the CLI.

## Consequences

- Commands (`deploy`, `pair`, `status`, `wake`, `stop`, `ssh`, `destroy`) default to the active **Installation** in `~/.config/hosted-orca/config.json`, while `list` and `use` switch between **Installations**.
- Contributors can pass `--local-build` to `orca-host deploy` to build from local `controller/` and `host/` directories during development.
- `orca-host pair` generates a **Controller Pairing** QR code and `orca-lifecycle://` link anytime without redeploying, and the **Lifecycle Controller** `GET /status` endpoint returns `host_app` and `region` so the **Lifecycle App** can display the full connection chain.
