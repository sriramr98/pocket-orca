# 03: Controller Pairing via QR scan and single-session auth

**What to build:** Complete **Controller Pairing** from a one-time pairing secret to a persisted device session: the **Lifecycle Controller** stores its single active session hash and pairing secret hash on persistent controller storage (`POST /pair`), revoking any prior session when re-paired, and the **Lifecycle App** scans a **Controller Pairing** QR code (or accepts manual paste) and saves the session token in platform secure storage.

**Blocked by:** 02: End-to-end Orca Host status check

**Status:** resolved

- [x] Go **Lifecycle Controller** persists controller state (pairing secret hash, active session token hash, and **Orca Host** identifiers) in a file-backed store on its data directory.
- [x] `POST /pair` validates a one-time pairing secret, issues a fresh bearer session token, invalidates the pairing secret, and replaces any prior active **Controller Pairing** session so old tokens receive `401 Unauthorized`.
- [x] Flutter **Lifecycle App** provides a **Controller Pairing** onboarding screen using `mobile_scanner` QR scanning plus manual URL/code entry, and persists credentials via `flutter_secure_storage` (with Android Auto Backup disabled).
- [x] Flutter **Lifecycle App** routes straight to the status screen when paired, and clears credentials / returns to **Controller Pairing** on explicit unpair or `401 Unauthorized`.
- [x] Go HTTP tests and Flutter widget tests cover pairing success, single-use rejection, prior-session revocation, secure storage persistence, and unpair/401 handling.

## Comments

Resolved on `feat/hosted-orca-mvp` (`73f8ef4`). `go test -count=1 ./...`, `go vet ./...`, `flutter analyze`, and `flutter test` all pass.
