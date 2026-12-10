# Separate Fly Apps with Private Host Helper

The **Lifecycle Controller** and the **Orca Host** run as two separate Fly Apps in `sin` (Singapore). The **Lifecycle Controller** uses the Fly Machines API for **Orca Host** lifecycle operations and calls a private 6PN helper (`orca-host-helper` on port `7070`) inside the **Orca Host** for **Orca Relay** status and mobile-only **Orca Pairing**.

## Considered Options

- **One Fly App for both Machines**: Rejected because Fly.io injects app secrets into every Machine in an app, scopes deploy tokens per app, and applies `auto_stop_machines` per app. Sharing one app would expose Fly API tokens and **Controller Pairing** secrets to the **Orca Host**.
- **Fly API-only Lifecycle Controller without a host helper**: Used in the initial MVP, then replaced by `orca-host-helper` so mobile **Orca Pairing** and **Orca Relay** status checks work from the **Lifecycle App** without SSH.

## Consequences

The **Lifecycle Controller** holds an app-scoped Fly deploy token restricted to the **Orca Host** Fly App and a bearer token (`ORCA_HOST_HELPER_TOKEN`) for `orca-host-helper`, scales to zero on HTTP traffic, and checks both Fly Machine state and **Orca Relay** status.
