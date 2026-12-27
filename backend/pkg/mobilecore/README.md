# `mobilecore` — Embedded Mobile Engine

`bryfo/pkg/mobilecore` exposes a `gomobile bind`-compatible facade over Bryfo's single-process SQLite runtime (`local` mode) for future iOS (`.xcframework`) and Android (`.aar`) native apps.

## gomobile Type Constraints

Every exported type, struct field, interface method, and `*Engine` method strictly uses types supported by `gomobile bind`:

- Basic scalars (`bool`, `int*`, `float*`), `string`, `[]byte`, `error`
- Exported structs in this package (`Config`, `*Engine`)
- Exported interfaces in this package with basic params/returns (`EventListener`)

These invariants are enforced automatically by `TestGomobileExportedSignatureCompliance` in `engine_test.go`.

## Runtime Lifecycle & Native Bridge

- **`Start(configJSON)` / `StartWithConfig(cfg)`**: Opens and migrates SQLite, probes blob storage writability, derives `SessionSecret` via HKDF from `EncryptionKey`, wires kill-switch/read-only/user-active guards and the mail ingest hook, reconciles scheduled work, starts `SQLiteWorker` and optional IMAP `IDLE`, and binds an HTTP server strictly to `127.0.0.1`.
- **`SetEventListener(listener)`**: Bridges structured logs (`OnLog`, zero-cost when nil) and key domain/lifecycle events (`mail.otp`, `mail.new`, `engine.paused`, `engine.resumed`, `engine.error`) via `OnEvent` so native shells can trigger local notifications without a live WebView.
- **`Pause()` / `Resume()` / `IsPaused()`**: Suspends IMAP `IDLE` and the loopback HTTP listener (with `PRAGMA wal_checkpoint(TRUNCATE)`) when backgrounded on iOS/Android, while keeping SQLite warm so `SyncNow()` and `GetUnreadSummaryJSON()` remain usable from `BGAppRefreshTask` / `WorkManager`. `Resume()` re-binds the previous port (falling back to `127.0.0.1:0`), restarts `IDLE`, and reconciles scheduled work.
- **`Stop()`**: Idempotently shuts down HTTP, SSE, `IDLE`, and `SQLiteWorker` whether running or paused, checkpoints the WAL, and closes SQLite.

## Remaining Native Build Steps

1. **System SQLite CGO driver for iOS & Android (`//go:build ios || android`)**: `modernc.org/sqlite` pulls in `modernc.org/libc`, which lacks full `gomobile` support on mobile targets. Add a build-tagged `dbx` driver using system `libsqlite3` (iOS) / NDK-linked SQLite (Android) while keeping pure-Go `modernc.org/sqlite` for desktop and Linux builds.
2. **Slim mobile API router split**: Factor out desktop/admin-only routes (e.g., `/admin/*`, static asset serving when bundled natively, unused middleware) behind a slim mobile router option to minimize binary size and startup memory.
3. **Native shell wrapper (Capacitor / Swift / Kotlin)**: Bundle `mobilecore.xcframework` / `mobilecore.aar`, bootstrap `WKWebView` / Android `WebView` with `X-Bryfo-Local-Boot`, wire `applicationDidEnterBackground` / `onStop` to `Pause()`, `applicationWillEnterForeground` / `onStart` to `Resume()`, and `BGAppRefreshTask` / `WorkManager` to `SyncNow()`.
4. **Native notifications & push**: Map `EventListener.OnEvent("mail.new" | "mail.otp", ...)` to `UNUserNotificationCenter` / `NotificationManager`, and optionally pair with a lightweight APNs/FCM wake relay for real-time delivery when the app is terminated.
