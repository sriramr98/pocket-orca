# 05: Snapshots and two-step Host Replacement

**What to build:** Manual **Host Replacement** and Fly Volume snapshot management across the **Lifecycle App**, **Lifecycle Controller**, and Fly.io **Host Provider**: the user can list snapshots, trigger an on-demand snapshot, restore a replacement Fly Volume and Fly Machine in `sin`, and keep the old Fly Machine and volume until the user confirms their removal.

**Blocked by:** 04: Wake and Stop lifecycle actions

**Status:** resolved

- [x] Fly.io **Host Provider** implements `ListSnapshots`, `CreateSnapshot`, `ReplaceHost` (create volume from `snapshot_id` in `sin` with compute hints, wait until `created`, create Machine mounted to that volume), and `ConfirmDeleteReplaced` (delete old Machine and old volume).
- [x] Go **Lifecycle Controller** serves `GET /snapshots`, `POST /snapshots`, `POST /replace`, and `DELETE /replace/old`, persisting pending old-resource IDs until explicit confirmation and preventing silent auto-replacement.
- [x] Flutter **Lifecycle App** lets the user view snapshots, create an on-demand snapshot, trigger manual **Host Replacement** from a chosen snapshot with clear progress/polling, and confirm deletion of the old **Orca Host** resources afterward.
- [x] Go integration tests, Fly.io HTTP contract tests, and Flutter widget tests cover snapshot listing/creation, two-step **Host Replacement**, keeping old resources on failure or before confirmation, and deleting old resources on confirmation.

## Comments

Resolved on `feat/hosted-orca-mvp` (`73f8ef4`). `go test -count=1 ./...`, `go vet ./...`, `flutter analyze`, and `flutter test` all pass.
