# Separate Fly Apps and Fly API-only Lifecycle Controller

The **Lifecycle Controller** and the **Orca Host** run as two separate Fly Apps in `sin` (Singapore), and the MVP **Lifecycle Controller** talks only to the Fly.io Machines API without an internal helper server inside the **Orca Host**.

## Considered Options

- **One Fly App for both Machines**: Rejected because Fly.io injects app secrets into every Machine in an app, scopes deploy tokens per app, and applies `auto_stop_machines` per app. Sharing one app would expose Fly API tokens and **Controller Pairing** secrets to the **Orca Host**.
- **Private-network helper inside the Orca Host**: Deferred because one-time setup runs from the user's Mac, and **Orca Pairing** authorization persists in **Host State**. Calling only the Fly.io Machines API avoids maintaining a second HTTP server inside the **Orca Host** for the MVP.

## Consequences

The **Lifecycle Controller** holds an app-scoped Fly deploy token restricted to the **Orca Host** Fly App, scales to zero on HTTP traffic, and checks only Fly Machine state. Mobile-only **Orca Pairing** and `orca-ide status --json` checks wait until a future private helper is added.
