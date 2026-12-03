# Persist machine-id inside Host State

The **Orca Host** container stores a stable `/etc/machine-id` inside its Fly Volume as part of **Host State**, alongside `$HOME`.

## Considered Options

- **Ephemeral container `/etc/machine-id`**: Rejected because `orcad` binds its headless secret-store sealing key (`$HOME/.orca/orcad-secret-store-*.json`) to `/etc/machine-id` by default, so container rebuilds or **Host Replacement** would lock out `account-session.json.enc` and Orca Relay credentials.
- **`ORCA_HEADLESS_SECRET_STORE=plaintext`**: Rejected because storing Relay credentials in plaintext trades away sealing encryption when persisting `/etc/machine-id` keeps encryption intact.

## Consequences

The **Orca Host** entrypoint restores `/etc/machine-id` from the mounted volume before starting `orca-ide serve`, so Orca Relay login and paired **Orca Client** sessions survive **Stop**, **Wake**, image updates, and snapshot-based **Host Replacement**.
