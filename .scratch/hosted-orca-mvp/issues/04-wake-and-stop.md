# 04: Wake and Stop lifecycle actions

**What to build:** Working **Wake** and **Stop** actions from the **Lifecycle App** through the **Lifecycle Controller** and Fly.io **Host Provider** adapter, including 60-second status polling on **Wake**, a ready prompt to switch to Orca Mobile, and a confirmation warning on **Stop** that running agents and terminals end while **Host State** stays safe.

**Blocked by:** 03: Controller Pairing via QR scan and single-session auth

**Status:** resolved

- [x] Fly.io **Host Provider** implements `Wake` and `Stop` against the Fly.io Machines API (`start` and `stop` endpoints), treating an already-started **Orca Host** on **Wake** and an already-stopped **Orca Host** on **Stop** as idempotent successes.
- [x] Go **Lifecycle Controller** serves synchronous `POST /wake` and `POST /stop` endpoints with no post-response background goroutines.
- [x] Flutter **Lifecycle App** runs **Wake**, polls `GET /status` every 2–3 seconds up to 60 seconds until started, displays a clear reminder to open Orca Mobile when ready, and shows a clear error on timeout.
- [x] Flutter **Lifecycle App** displays a confirmation warning before calling **Stop**, explaining that running agents and terminals end while **Host State** stays safe.
- [x] Go HTTP tests, Fly.io HTTP contract tests, and Flutter widget tests cover idempotent **Wake**/**Stop**, 60-second **Wake** polling and timeout, and the **Stop** warning confirmation flow.

## Comments

Resolved on `feat/hosted-orca-mvp` (`73f8ef4`). `go test -count=1 ./...`, `go vet ./...`, `flutter analyze`, and `flutter test` all pass.
