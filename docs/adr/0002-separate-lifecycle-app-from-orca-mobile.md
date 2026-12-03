# Keep coding in Orca Mobile

Hosted Orca uses a small Flutter Lifecycle App for Host lifecycle operations rather than building another coding client. Actual work remains in the official Orca Mobile app, using Orca Relay by default or Tailscale as an alternative.

## Consequences

There are deliberately two apps and two pairing flows: Controller Pairing for the Lifecycle App and Orca Pairing for Orca Mobile. Routine handoff asks the user to switch apps because Orca has no supported third-party deep link for opening an already paired Host. The Lifecycle App may display Orca's official short-lived pairing offer during mobile-only initial setup, but it contains no chat, editor, terminal, repository browser, or agent interface.
