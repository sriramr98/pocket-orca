# 02: End-to-end Orca Host status check

**What to build:** The initial Go **Lifecycle Controller** and Flutter **Lifecycle App** wired end-to-end through the **Host Provider** seam so an authenticated mobile user can open the **Lifecycle App**, query `GET /status`, and see whether the **Orca Host** is stopped, starting, started, stopping, or missing.

**Blocked by:** None (can start immediately)

**Status:** resolved

- [x] Repository sets the Go toolchain version for `asdf` (`golang 1.27.1`), initializes the Go module for the **Lifecycle Controller**, and initializes the Flutter project for the **Lifecycle App**.
- [x] Go **Host Provider** interface defines lifecycle operations (`Status`, `Wake`, `Stop`, `ListSnapshots`, `CreateSnapshot`, `ReplaceHost`, `ConfirmDeleteReplaced`), and the Fly.io **Host Provider** implements `Status` against Fly.io Machines API responses.
- [x] Go **Lifecycle Controller** serves `GET /status` behind bearer token authentication and maps **Host Provider** states to `stopped`, `starting`, `started`, `stopping`, and `missing`.
- [x] Flutter **Lifecycle App** displays **Orca Host** status from the **Lifecycle Controller** with clear loading, error, and refresh states.
- [x] Go integration tests (against an in-memory fake **Host Provider**), Fly.io HTTP contract tests (against `httptest.Server`), and Flutter widget tests (against a fake controller client) pass.

## Comments

Resolved on `feat/hosted-orca-mvp` (`73f8ef4`). `go test -count=1 ./...`, `go vet ./...`, `flutter analyze`, and `flutter test` all pass.
