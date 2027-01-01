# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.5.0] - 2027-01-01

### Added
- **Hot-Switchable Multi-Design-System Native Architecture (`Liquid Glass` ⇄ `MIUIX` ⇄ `MD3E`, `client/`)**:
  - **Restrained Liquid Glass & Impeller Optical Shader (`client/shaders/liquid_glass.frag`)**: Added an MIT-licensed Impeller `FragmentShader` (`ui.ImageFilter.shader` with seamless `ImageFilter.blur` fallback on Skia/headless runners) implementing Apple-style squircle bezel refraction, configurable frost/hybrid/clear modes (defaulting to calm `frosted`), and Fresnel specular rim lighting strictly scoped to floating navigation and reading chrome while keeping mail lists and prose opaque at 120Hz.
  - **Authentic MIUIX (HyperOS) Design System**: Added upstream HyperOS-aligned light/dark OLED palettes, borderless `20dp` continuous squircle cards, Folme spring physics, floating capsule dock + circular Compose FAB, and HyperOS `SuperSwitch`.
  - **Authentic MD3E (Material 3 Expressive) Design System**: Added Android 16 expressive tonal palettes (`primaryContainer` + lavender `tertiaryContainer`), an automatic **88px Desktop Navigation Rail** freeing +140px reading width, `3dp`-gap connected card stacks (`24dp` outer / `8dp` inner corners), connected shape-morphing button groups, vibrant floating bottom toolbar + `18dp` rounded-square expressive FAB, and checkmark-thumb switches.
  - **Zero-Restart Live Switching in Settings**: Added unified `Liquid Glass | MIUIX | MD3E` switching (`DesignSystemPicker` + `LiquidGlassModePicker`) cleanly inside Client Settings, persisted via `ClientSettings.designSystem` and `ClientSettings.liquidGlassMode`, keeping the main workspace chrome uncluttered.
- **Native Mobile Floating Bottom Navigation (`client/lib/features/mail/mail_workspace_shell.dart`)**: Added a thumb-reachable 4-tab floating bottom bar (`Inbox / Brief / Feed / Settings`) paired with a detached Compose FAB that hides cleanly inside the reading view.

### Changed
- **Restrained App Onboarding & Progressive-Disclosure Settings (`client/`)**: Replaced ops/SaaS copy on Onboarding with calm product messaging, grouped Client Settings toggles using `BryfoAdaptiveSwitch`, and moved low-level local engine port, tray hibernation, and TOFU certificate controls into an expandable `Advanced & Local Engine` section.

## [0.4.2] - 2026-12-29

### Added
- **In-App Auto-Update Download, SHA-256 Verification & Native Installation (`client/`)**:
  - **Android**: Added ABI-aware APK selection (`arm64-v8a` vs `universal`), scoped `FileProvider` (`cache-path bryfo-updates/` only), `REQUEST_INSTALL_PACKAGES` permission prompt with automatic resume upon returning from Android Settings, and native installer handoff via `dev.bryfo.mobile/updater`.
  - **Desktop (Linux, Windows, macOS)**: Added atomic in-place Linux `$APPIMAGE` replacement with graceful local Go sidecar shutdown and detached relaunch, Linux `.deb`/`.tar.gz` handoff, Windows Inno Setup `setup.exe` launch after cleanly stopping the local sidecar (plus Explorer reveal for portable builds), macOS Universal `.dmg` mount/open, and iOS release-page fallback.
  - **Security & UX**: Enforced a strict HTTPS GitHub Releases origin allowlist and fail-closed streaming SHA-256 verification against `SHA256SUMS-android.txt` / `SHA256SUMS-desktop.txt`, added silent startup checks (12-hour throttle, persisted `autoCheckUpdates` toggle and `skippedUpdateVersion`), live progress/speed/cancel `AppUpdateDialog`, and an inline update status card in Client Settings.

### Changed
- **Swipe-to-Reveal Persistent Action Buttons (`client/lib/features/mail/widgets/thread_list_pane.dart`)**: Replaced auto-executing horizontal swipes with a native reveal-on-swipe action tray (`Archive` + `Delete` on left swipe; `Mark Read` / `Mark Unread` on right swipe) that stays open until explicitly tapped, enforcing single-open-row coordination across scroll, folder switch, multi-select, and row taps while preserving the 36px screen-edge back-gesture guard.

## [0.4.1] - 2026-12-29

### Fixed
- **Android/iOS CGO SQLite Out-of-Order `$N` Placeholder Binding (`backend/internal/dbx/sqlite.go`)**: Rewrote PostgreSQL-style numbered placeholders (`$1`, `$2`, ...) to SQLite native positional placeholders (`?1`, `?2`, ...) outside string literals, quoted identifiers, and comments in `sqliteDB` and `sqliteTx`. Fixes silent zero-row misbinding on `mattn/go-sqlite3` (CGO) that broke Undo restoration (`BatchUpdateThreads` `action=inbox`) and Inbox OTP verification code pills (`ThreadOTPs`) on mobile.
- **Mobile Swipe Ergonomics & Batch Undo Actions (`client/lib/features/mail/`, `client/lib/features/feed/`, `client/lib/shared/widgets/undo_toast.dart`)**: Replaced Flutter's hair-trigger `Dismissible` with a custom `_SwipeableThreadRow` featuring 36px left/right edge-gesture guards, a 24px deadzone, rubber-band damping, and distance-only commit thresholds (`>= max(120px, 42% width)`) without fling-velocity misfires; aligned client batch actions to canonical backend verbs (`inbox`, `archive`, `spam`, `mark_read`, `mark_unread`) with instant optimistic Undo restoration and pre-captured `ScaffoldMessenger` state.
- **Mobile System Back Navigation, AI Assistant Bottom Sheet & UI Polish (`client/lib/features/mail/`, `client/lib/features/compose/`)**: Wrapped the mobile workspace in `PopScope` so Android system Back closes the reading pane, exits multi-select, and returns to Inbox instead of exiting the app; added a modal bottom sheet for the AI Assistant on mobile and tablet (preserving the docked desktop sidebar); removed duplicate `From` alias dropdowns in Compose when no send-as aliases exist; and tightened tracking-pixel banner buttons in `ThreadViewPane`.

## [0.4.0] - 2026-12-28

### Added
- **Unified 5-Platform Native Flutter Client (`client/`)**: Replaced the separate Electron (`desktop/`) and Kotlin WebView (`mobile/android/`) clients with a single native Flutter codebase covering **Linux, macOS, Windows, Android (`dev.bryfo.mobile`, `minSdk 26`), and iOS**. Connects exclusively over Bryfo REST/SSE APIs with zero embedded `web/dist` bundle.
- **Dual-Layer Native Mail Rendering & `DESIGN.md` 5-Skin Parity**: Combines native Flutter rendering for lightweight threads/UI with sandboxed WebView rendering for complex HTML emails, synchronized with all 5 Bryfo theme skins (`contrast`, `default`, `glass`, `mouve`, `brutalism`) and light/dark/system modes.
- **Encrypted Persistent Session Cookies & Pure-API Local Engines**: Stores workspace session cookies encrypted at rest via platform keychain storage and pairs Flutter with pure-API zero-Redis SQLite engines (`client/build/sidecar/bryfo` with `-tags local_lite` on desktop and `mobilecore.aar` with `-tags "sqlite_fts5 mobile local_lite"` on Android, dropping `web/dist` completely).
- **5-Platform Packaging Scripts (`client/scripts/package-*.{sh,ps1}`)**:
  - **Linux**: Produces `.tar.gz`, Debian `.deb` (installing to `/opt/bryfo/` with `/usr/local/bin/bryfo` symlink and full freedesktop `hicolor` icons `16x16`–`512x512`), and **`gzip`-compressed `.AppImage`** (never `xz`, eliminating multi-second FUSE cold-start decompression).
  - **macOS**: Produces universal (arm64 + x64) `Bryfo-<ver>-mac-universal.dmg` and `.zip` with embedded sidecar (`Contents/MacOS/bin/bryfo` + symlinked `Contents/Resources/bin/bryfo`) and Developer ID or ad-hoc signing.
  - **Windows**: Produces `Bryfo-<ver>-win-x64-portable.zip` and Inno Setup `setup.exe` with `bryfo://` URI handler, `app_icon.ico`, Start Menu and optional Desktop shortcuts, keeping the Go sidecar isolated at `bin\bryfo.exe`.

### Changed
- **Unified CI/CD Workflows & Size Budgets (`.github/workflows/`, `scripts/check-size-budgets.mjs`, `Makefile`)**:
  - Replaced legacy `desktop` / `android` CI jobs with `flutter-client` (analyze, test, Linux release build, `local_lite` sidecar isolation + budget) and `android-mobilecore` (`mobilecore` tests, arm64 AAR build + budget, Flutter APK debug build).
  - Upgraded `desktop-release.yml` (native `linux-x64`, `linux-arm64` via `ubuntu-24.04-arm`, universal `macos` via `macos-15-intel` + `lipo` Go sidecar, `windows-x64`) and `android-release.yml` (zero web build step, split `arm64-v8a` APK + universal APK + signed AAB with intermediate resource cleanup).
  - Tightened `scripts/check-size-budgets.mjs` Android AAR budgets (`<= 32 MiB` dual-ABI / `<= 22 MiB` single-ABI arm64) and integrated `local_lite` forbidden-dependency enforcement; replaced stale `Makefile` targets with `client-*` targets; and aligned server/MCP/IMAP ID/Web/Flutter versions to **`0.4.0`**.

## [0.3.0] - 2026-12-28

### Added
- **Multi-Workspace Electron Desktop Client (`desktop/`)**: Isolated `WebContentsView` workspaces uniting Bryfo Cloud, Self-Hosted instances (PKCE `bryfo://` OAuth handoff via `POST /api/v1/auth/desktop/exchange` and per-host TLS certificate pinning), and an embedded zero-Redis local SQLite sidecar (`BRYFO_LOCAL_BOOT_TOKEN`, graceful HTTP shutdown + stdin EOF fallback, fail-closed OS keychain `safeStorage` `master.key.enc` handling with `0600` fallback only on fresh headless Linux installs), plus `electron-updater` integration and 5-platform release automation (`.github/workflows/desktop-release.yml` for Linux x64/arm64, macOS arm64/x64, and Windows x64).
- **Dual-DB PostgreSQL + Zero-Redis SQLite Local Mode (`internal/dbx`, `internal/localbus`, `queue/sqlite_worker.go`, `ai/search_sqlite.go`, `ai/user_config_store.go`)**: Added `DEPLOYMENT_MODE=local` (`DATABASE_URL=sqlite://./data/bryfo.db`), portable `dbx` SQL abstraction enforced by `TestDualDBDialectLint`, SQLite core schema migrations (`0001_core_init.sql`, `0002_passkeys.sql`) enforced by `TestSQLiteMigrationsAndCoreSchemaParity`, FTS5 local search, decoupled personal BYOK AI configuration in local mode, dual-DB `bryfo rotate-keys`, and in-process `localbus` events/jobs without requiring PostgreSQL or Valkey.
- **WebAuthn Passkeys (PostgreSQL `0022_passkeys.sql` & SQLite `0002_passkeys.sql`)**: Added passwordless sign-in, passkey Step-Up verification with strict ownership checking (`403 PASSKEY_OWNERSHIP_MISMATCH`), Signal API `404 PASSKEY_NOT_FOUND` cleanup, authenticator `clone_warning` tracking, and rename/delete management endpoints under `/api/v1/auth/passkeys/*`.
- **Encrypted Web → Local One-Click Migration (`POST /api/v1/account/export` & `POST /api/v1/account/restore`)**: Supports `config_only` and `full` `.zip` migration bundles with optional `credentials_vault.json` encrypted using **Argon2id (`t=3, m=64 MiB, p=2`) + AES-256-GCM** (`min 12` char passphrase), true O(1)-RAM streaming multipart restore, Step-Up/SSRF/quota enforcement, and idempotent transactional restore of accounts, labels, rules, templates, contacts, notes, trusted senders, screener/unsubscribe state, privacy overlay, AI preferences, and offline mail.
- **Embeddable Local Engine Facade (`backend/pkg/mobilecore/`)**: Reusable Go package exposing the zero-Redis SQLite Bryfo runtime with `Pause()`/`Resume()`, `SyncNow()`, ingest hooks, and structured native event/log callbacks, compiled via `-tags "sqlite_fts5 mobile"` with CGO SQLite (`mattn/go-sqlite3`) on Android/iOS.
- **Native Android Client (`mobile/android/`) & Release Pipeline (`.github/workflows/android-release.yml`)**: Added Kotlin + Jetpack Compose Android shell (`dev.bryfo.mobile`, `minSdk 26`) supporting Bryfo Cloud, Self-Hosted (with TOFU TLS pinning), and embedded local SQLite (`mobilecore.aar`), Edge-to-Edge theme sync, LIFO WebView back-press bridge (`window.__BRYFO_HANDLE_BACK__`), `WorkManager` background sync with one-click OTP copy notifications, streaming Web → Local migration, Android 14+ Passkey guidance (`/.well-known/assetlinks.json`), CI verification (`ci.yml` `android` job), and automated APK/AAB GitHub Releases (`v*.*.*` and `android-v*.*.*`).

### Changed
- **Full-Platform Performance & Footprint Optimization (Backend, Web, Desktop, Android, CI)**:
  - **Go `local_lite` Build Tag & Runtime Memory Tuning (`backend/`)**: Eliminated AWS SDK v2, Stripe, GoPay, Prometheus, Asynq, Sentry, OIDC, WebAuthn, Stalwart mailserver, and embedded `pi_models.json` from Desktop sidecar (`-tags local_lite`, −12.1 MiB) and Android `mobilecore.aar` (`-tags "sqlite_fts5 mobile local_lite"`). Added platform-tiered SQLite PRAGMAs (mobile `cache_size=-4000` / 2 readers / 12 MiB cap vs desktop `cache_size=-8000` / 64 MiB mmap), Go `SetMemoryLimit`/`SetGCPercent` (mobile 48 MiB, desktop 96 MiB, Docker cgroup v2 85%), `mobilecore.Engine.TrimMemory()` + `FreeOSMemory()` on background pause, PostgreSQL `QueryExecModeCacheStatement`, pooled 32 KiB local blob I/O, and zero-CPU Brotli/Gzip precompressed SPA serving with `immutable` asset caching.
  - **Web SPA Bundle, CSS & Modern Web Polish (`web/`)**: Reduced entry `index.js` by 42% raw / 56% Brotli (`629.8 → 365.5 KiB raw / 84.2 KiB br`) and `index.css` by 36% (`542.3 → 349.3 KiB raw`) via async `LazyMotion`, on-demand locale/namespace loading, selective HeroUI component CSS imports, Geist Latin-only font subsetting (`11 → 4` woff2 files, −43%), build-time Brotli-11/Gzip-9 sidecars, lazy media/iframes, `scheduler.yield()` helper, and static-import-safe `prune-local-webdist.mjs`.
  - **Desktop Electron Memory & Packaging (`desktop/`)**: Enabled default-on tray deep hibernation (`trayHibernateAfterMinutes = 5`) that releases active `WebContentsView` renderers while keeping the Go sidecar alive for local notifications, added 30-minute idle Local sidecar auto-suspend, capped V8 heap (`--max-old-space-size=256`), enabled `compression: maximum` + `after-pack.mjs` Chromium locale pruning (`en-US`/`zh-CN`/`zh-TW`), and synced pruned offline `web-dist` in `desktop-release.yml`.
  - **Android Native DEX & Memory Slimming (`mobile/android/`)**: Replaced `material-icons-extended` with `material-icons-core` + lightweight `BryfoIcons` (−29.9 MiB raw Debug DEX), enabled R8 Full Mode + `localeFilters` (`arm64-v8a` Release APK **16 MiB**, Debug **28 MiB**), wired `BryfoApp.onTrimMemory()` to `localEngineHost.trimMemory()`, buffered `WebAssetExtractor` I/O, and added battery-not-low background sync constraints.
  - **CI Performance & Size Budget Guardrails (`scripts/check-size-budgets.mjs`, `.github/workflows/ci.yml`)**: Enforced Web entry JS/CSS/font budgets, Desktop `local_lite` sidecar size + forbidden-dependency checks, and Android `mobilecore.aar` arm64 size + dependency isolation checks in CI.

### Fixed
- **Android Local Loopback Proxy Bypass, Onboarding Persistence & WebView Error Recovery (`mobile/android/`)**: Forced `Proxy.NO_PROXY` on loopback (`127.0.0.1`, `localhost`, `::1`) across `LocalEngineHost` and `CertPinTrust` so device/VPN HTTP proxies never break local bootstrap or leak loopback tokens; made `WorkspaceStore.setOnboardingCompleted` persist atomically via `NonCancellable` before emitting state transitions; surfaced local bootstrap and main-frame WebView load errors with a native retry overlay; and enabled Android 15 predictive back (`android:enableOnBackInvokedCallback="true"`).
- **Concurrent Multi-Platform Release Asset Publishing (`.github/workflows/desktop-release.yml`, `.github/workflows/android-release.yml`)**: Added race-safe `gh release create || gh release upload --clobber` fallback when Desktop and Android release pipelines finish concurrently on a shared `v*.*.*` tag, and aligned server/MCP/IMAP ID/Web/Desktop/Android versions to `0.3.0`.

## [0.2.6] - 2026-12-08

### Added
- **Project UI Design Specification (`DESIGN.md`, `AGENTS.md`, `CLAUDE.md`)**: Documented Bryfo's 5-skin semantic color roles (`>= 4.5:1` contrast for `< 14px` text), `11px` minimum typography floor (`tabular-nums` on counts/timestamps), border hierarchy (`.button--ghost`, `.surface--secondary`, `.bryfo-nav-active-pill`, `.tabs__indicator`), `@container`-driven reading-pane responsiveness, and dark-mode sandboxed email invariants.

### Changed
- **End-to-End Visual Hierarchy & Multi-Skin Polish (`web/src/`)**:
  - **Mail Workspace (`ThreadList`, `ThreadView`, `Sidebar`, `ComposeModal`, `AISidebar`, `FeedView`, `DigestsView`, `SettingsModal`, `OnboardingCard`, `AddAccountModal`, `MCPApprovalModal`, `AttachmentPreviewModal`)**: Moved semantic search inline with on-focus quick filters; marked selected threads with a `3px` left accent bar and borderless `6px` dot + localpart account indicators; folded earlier read history messages in multi-message threads by default with one-click expand/collapse; switched `ThreadView` toolbar to `@container` single-line responsiveness; unified `inlineLabel` recipient fields across inline reply and `ComposeModal`; and eliminated nested heavy borders across all 5 skins (`contrast`, `default`, `glass`, `mouve`, `brutalism`).
  - **Account Center, Admin Console, Auth & Legal Pages (`AccountRoutes`, `AdminLayout`, `AuthPage`, `PrivacyPage`, `TermsPage`)**: Unified compact topbars (`LanguageSwitcher`, `ThemeSwitcher`, `ThemeSkinPicker`), replaced multi-card boxes on `/account/*`, `/admin`, `/privacy`, and `/terms` with cohesive tonal `1px` hairline matrices and editorial dividers, and enforced the `11px` font-size floor across the entire SPA.

### Fixed
- **Dark-Mode Sandboxed HTML Email Canvas (`ThreadView.tsx`, `FeedView.tsx`)**: Synced `<meta name="color-scheme">` and iframe `colorScheme` (`light` / `dark`) with the active workspace theme so Chromium no longer paints an opaque white iframe canvas behind light adaptive text in dark mode.
- **Shadowless-Skin `<Tabs>` Indicator & Playwright E2E Alignment (`index.css`, `web/e2e/ui-ux-audit.spec.ts`)**: Added crisp inset active borders for `.tabs__indicator` under `contrast` and `brutalism` skins, updated `SettingsModal` (`7` mail-scoped tabs) + `/account/*` Playwright E2E audits, and bumped RFC 2971 `IMAP ID` client version to `0.2.6`.

## [0.2.5] - 2026-12-07

### Added
- **Dedicated Two-Column Account Center (`/account/*`, `web/src/features/account/`)**:
  - Added a responsive `236px` sticky-rail Personal Center working across both `self_hosted` and `cloud` modes, decoupling account security, active device sessions, MCP agent tokens, subscriptions, order receipts, and GDPR data sovereignty from the mail workspace settings modal.
  - Added `/account` Overview with semantic `4px` quota meters (`QuotaMeter`), `/account/profile` with inline display-name editing (`PATCH /api/v1/auth/profile`) and sign-in method indicators (`has_password`, `has_oidc`, `totp_enabled`), `/account/devices`, `/account/subscription` (with transparent zero-data-loss, zero-fee BYOK, and MIT portability guarantees), `/account/orders`, and `/account/data`.
  - Added two-column **"Erased from Bryfo vs Completely Unaffected on Provider Mail Servers"** (`DualImpactChecklist`) confirmations to both account erasure and external mailbox disconnection flows.

### Changed
- **Streamlined Mail Workspace `SettingsModal` & Seamless `/billing` Redirect**: Focused `SettingsModal` on the 7 high-frequency mail and AI workflow tabs while forwarding legacy `/billing*` URLs (including `?stripe=success&order=...` payment return parameters) directly to `/account/subscription`.

## [0.2.4] - 2026-12-07

### Fixed
- **Microsoft `XOAUTH2` Mailbox Connection Profile Resolution (`internal/mail/xoauth2.go`)**: Extracted and validated user identity claims (`iss`, `aud`, `exp`, `email` / `preferred_username` / `upn`) directly from the back-channel OIDC `id_token` during OAuth code exchange before falling back to provider `userinfo` endpoints, fixing `HTTP 401 InvalidAuthenticationToken` failures on personal `@outlook.com` (MSA) and Microsoft 365 accounts whose `access_token` is scoped to `outlook.office.com` IMAP/SMTP.
- **Thread List Fast Downward Scroll Stability (`web/src/components/ThreadList.tsx`, `web/src/app/App.tsx`)**: Decoupled `selectedThreadId` scroll-into-view from background layout measurements, page appends, and SSE cache refreshes; preserved live `scrollTop` and adaptive measured row heights across the `VIRTUAL_THRESHOLD` (`60` threads) transition; aligned flex `ROW_GAP` virtual spacer heights with `[overflow-anchor:none]`; and marked background `threads` query invalidations `cancelRefetch: false` so SSE classification updates never interrupt in-flight pagination.
- **Jev Admin Probe Origin-Change Guard (`internal/ai/jev.go`)**: Enforced `API_KEY_REQUIRED_ON_ORIGIN_CHANGE` before upstream DNS resolution in `ProbeJev`.

### Changed
- **Native Multi-Arch Docker Cross-Compilation (`Dockerfile`)**: Pinned `web-builder` and `backend-builder` stages to `--platform=$BUILDPLATFORM` with `GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH}` so multi-arch `linux/amd64` + `linux/arm64` builds avoid QEMU emulation during SPA bundling and Go compilation.

## [0.2.3] - 2026-12-07

### Added
- **Native TypeSafe Jev (`System One`) Decision Engine Integration (`internal/ai/jev.go`, `/admin/ai`)**:
  - **Sub-100ms Parallel Inbox Triage & Calibrated OTP Slot Arbitration**: Evaluates inbox category (`primary | updates | newsletters | promotions | social`), zero-leak masked OTP candidate slots (`none | cand_1..cand_K` with calibrated probability gating), `needs_reply`, and `prompt_injection` in a single `/v1/systemone` forward pass, with automatic fallback to the configured generative model on upstream errors and strict BYOK isolation.
  - **Proactive Auto Pre-Draft Gate, `AI Briefs` Actionability Signal & Injection Alerting**: Uses cached or fast-pass `needs_reply` probabilities to skip expensive generative `compose` pre-drafting on FYI/automated notifications, feeds reply-probability signals into `AI Briefs` highlight ranking, and elevates system guardrails when `prompt_injection` risk is flagged.
  - **Envelope-Encrypted Admin Configuration & Live Probe**: Added `KeyRing`-encrypted `ai_jev_*` settings (`bryfo rotate-keys` compatible, `API_KEY_REQUIRED_ON_ORIGIN_CHANGE` protected, Valkey hot-reloaded), `POST /api/v1/admin/ai/jev/probe`, and the `JevDecisionPanel` card in `/admin/ai`.

## [0.2.2] - 2026-12-07

### Added
- **Outer One-Click Verification Code (OTP) Extraction & Copy (Migrations `0020`–`0021`)**:
  - **Three-Tier Candidate-Slot Hybrid Engine (`internal/mail/otp.go`, `internal/ai/classifier.go`)**:
    - **Tier 0 (Structured Protocols)**: Resolves IETF `OTP-Token` headers, HTML `autocomplete="one-time-code"` fields, and W3C `@domain #code` origin-bound codes deterministically at ingest (`0ms`).
    - **Tier 1 (Multi-Feature DOM & Multilingual Scorer)**: Extracts 4–8 character alphanumeric codes, `G-482910`, `3-3` / `4-4` grouped digits, and segmented single-character HTML boxes (`<td>`/`<span>` cells) across EN/ZH/JA/KO/EU templates using lexical proximity, confirm-email subjects, validity TTL (`expires in` / `分钟内有效`) + confidentiality co-occurrence, CSS `rem`/`em`/`pt` typography, `font-weight: 600–900`, `letter-spacing`, monospace/callout boxes, and MJML `font-size: 0px` wrapper inheritance, while excluding URLs, amounts, dates, phone numbers, card/phone tail digits, static anti-phishing footers, booking/parcel/postal/order references, promo codes, and hyphenated compound tokens.
    - **Tier 2 (Zero-Leak Slot-Masked AI Piggyback & DB Settlement)**: Piggybacks on existing `TaskAIClassify` requests at zero extra AI calls by replacing local candidates with opaque `[[CAND_1]]..[[CAND_K]]` placeholders before PII redaction so raw OTP digits never leave the server, resolving `{cat, otp: 0..K}` into `messages.otp_code` / `otp_checked` for `O(1)` list reads, rescuing novel phrasing/languages, revoking semantic decoys, and suppressing `Spam`, `Trash`, `Promotions`/`Newsletters`, and `DMARC`/`SPF` failures lacking `DKIM=pass`.
  - **Three Outer Surfaces (`ThreadList`, `mail.otp` SSE & Web Push)**: Renders one-click `OTPButton` pills on thread rows and `AI Search` hits (marks unread threads read without opening detail or clearing multi-select, with mobile `40px` touch/swipe isolation and search/custom-folder cache sync), delivers non-replayable `PublishLive` `mail.otp` arrival toasts within a 15-minute window (including Tier 2 rescued arrivals), and prepends localized OTP prefixes to Web Push previews under `hide_preview` lock-screen protection.
- **NetEase 163 Mail Preset & `IMAP ID` Metadata**: Added built-in `netease163` provider preset (`imap.163.com` / `smtp.163.com`) and enriched RFC 2971 `IMAP ID` client identification.
- **Local Blob Writability Probe & Sync Error Surfacing**: Added startup `ProbeWritable` checks on local `/data/blobs`, Prometheus writability telemetry, and sidebar sync-error indicators for root-owned host volume mounts.
- **Root Quick-Start Compose & Expanded Documentation**: Added clean root `docker-compose.yml` + `.env.example` for two-file `curl` deployment, added `docs/USER_GUIDE.md`, `docs/ADMIN_GUIDE.md`, and `docs/README.md`, standardized `docs/MAILSERVER_API_CONTRACT.md` in English, and documented first-boot `BOOTSTRAP_ADMIN_*` seeding, LAN HTTP `APP_PUBLIC_URL` origin rules, and per-provider mail setup.

### Fixed
- **Post-SMTP Sent-State Fallback & SSE Envelope Unwrapping**: Persist `sent` message state even when post-delivery raw MIME blob writes fail on misconfigured local storage, and unwrap `payload` envelopes on external `archive`/`trash` `thread.updated` SSE undo toasts.

## [0.2.1] - 2026-12-06

### Changed
- **Pre-Built Multi-Arch Images by Default (`deploy/docker-compose.yml`)**: Switched `app` to pull `${BRYFO_IMAGE:-ghcr.io/bryfo/bryfo:latest}` by default (keeping local `build:` commented out for source builds) and pointed `postgres` directly at `pgvector/pgvector:pg17`, removing the redundant `deploy/postgres/Dockerfile` wrapper so self-hosters can launch without local compilation.
- **High Contrast Default Skin & Synced Model Catalog**: Defaulted new sessions to the WCAG AAA High Contrast theme skin and updated the embedded `@earendil-works/pi-ai` catalog to `v1.8.0` (`43` providers, `1,839` models).

### Fixed
- **AI Digest Truncation & Locale Lookup**: Increased reasoning token headroom to prevent premature truncation during `AI Briefs` generation and tightened locale fallback resolution.
- **CI Dependency Audit, Model Sync Workflow & Documentation Alignment**: Pinned patched `cross-spawn` (`>=7.1.2`) and `glob` (`^14.0.7`) overrides in `web/package.json` (`0` audit advisories), updated AI catalog tests and `sync-models.yml` coverage, aligned redeem code placeholders (`BRYFO-XXXX-XXXX-XXXX`), and synced `DEPLOYMENT.md` / `operations.md`.

## [0.2.0] - 2026-11-29

### Added
- **Calm Reading & Proactive AI Assistance (M6, Migration `0019`)**:
  - **Newsletter Magazine Stream (`The Feed`)**: `GET /api/v1/feed` aggregates approved newsletter and `List-Unsubscribe` threads across accounts with rewritten `cid:` inline image URLs, `unread_only` filtering, and pagination, rendered in a continuous scrollable stream inside CSP-sandboxed auto-resizing `<iframe sandbox="allow-same-origin">` cards with inline mark-read, archive, and RFC 8058 unsubscribe.
  - **Twice-Daily & On-Demand AI Briefs (`AI Briefs`)**: Hourly Asynq sweep (`morning` `08–09` / `evening` `18–19` windows with Valkey 36-hour idempotency dedup) plus `POST /api/v1/ai/digests/generate` manual generation, bidirectional PII redaction, clickable `Needs Action` vs. `Updates & Reads` highlights, `ai.digest_ready` SSE live refresh, and `POST /api/v1/ai/digests/{id}/archive-low-priority` one-click batch archiving.
  - **Opt-In Auto Pre-Drafting (`is_ai_predraft`)**: User-controlled `auto_predraft_enabled` gate (default `false`) pre-drafts voice-matched, PII-redacted replies to actionable primary Inbox threads strictly as unsent drafts (`is_draft = TRUE, is_ai_predraft = TRUE`, never auto-sent), with dedicated `ThreadView` review/edit and discard actions.
- **Triage Workflows, Personal Voice & Attachment Hybrid Search (M5, Migration `0018`)**:
  - **First-Time Sender `Screener`**: Optional gatekeeper (`users.screener_enabled`, `screener_senders`) holds first-time strangers outside `Inbox` until explicitly allowed or blocked by exact address or `@domain`.
  - **Subscription Audit & Bulk RFC 8058 Unsubscribe**: `GET /api/v1/subscriptions` and `POST /api/v1/subscriptions/bulk-unsubscribe` (`<= 20` senders, `3` concurrent via `netguard`) with optional historical Inbox batch archive.
  - **No-Reply Follow-Up Reminders (`Awaiting Reply`)**: Per-thread and outbound send `followup_at` (`1d` / `3d` / `7d`) reminders that auto-clear upon external replies and bump overdue threads back to `Inbox` via `TaskFollowupWakeup`.
  - **PII-Redacted Personal Writing Style & Plain-English Rule Compiler**: `POST /api/v1/ai/my-style/learn` strips quotes/signatures from `Sent` mail and passes text through mandatory PII redaction before extracting user voice preferences; `POST /api/v1/ai/rules/generate` compiles plain-English prompts into validated `MailRuleInput` filter rules.
  - **Bounded Local Attachment Hybrid Search (`<= 2 MiB`)**: Pure-Go streaming text extraction (`8 MiB` zip-bomb guard, `4,000`-rune cap) for `.txt`, `.csv`, `.html`, `.docx`, `.xlsx`, `.pptx`, and `.pdf` attachments into `pg_trgm` lexical and `pgvector` HNSW semantic search.

## [0.1.1] - 2026-11-28

### Changed
- Adopted the isometric folded-envelope **B** brand mark across the web workspace and documentation, and refreshed bilingual `README.md` / `README.zh-CN.md` with adaptive light/dark visuals.

### Fixed
- Prevented duplicate PWA service-worker update prompts, fixed mobile `SettingsModal` viewport overflow, bumped Go to `1.26.11` and `go-jose` to `v4.1.9`, and configured Dependabot to ignore major-version jumps.

## [0.1.0] - 2026-11-28

### Changed
- **Rebrand to Bryfo & English-Default Open-Source Standardization**:
  - Renamed the project, Go module/CLI (`cmd/bryfo`), Docker runtime user (`bryfo:bryfo`), session cookie (`bryfo_session`), HTTP headers (`X-Bryfo-Step-Up`, `X-Bryfo-Timezone`, `X-Bryfo-Web-Build`, `X-Bryfo-Web-Target-Since`), Prometheus metrics (`bryfo_*`), MCP server identity (`bryfo-mail`), and `BRYFO_*` environment variables to **Bryfo**.
  - Standardized default locale fallback across backend, frontend, CI templates, scripts, and repository documentation to English (`en`), with full Simplified Chinese (`zh-CN`) localization preserved (`README.zh-CN.md`).
  - Enforced `X-Robots-Tag: noindex, nofollow` and restrictive `/robots.txt` (`Disallow: /`) on the open-source application server while keeping a scrubbed `GET /api/v1/public/plans` endpoint for decoupled marketing deployments.

### Added
- **Commercial Cloud, Dual-Currency Billing, Dedicated Admin Console & i18n Platform (C0-C4)**:
  - **Dual-Mode Architecture & Dedicated Admin Console (`/admin/*`)**: Unified `DEPLOYMENT_MODE=self_hosted|cloud` and `BILLING_ENABLED` flags with physically lazy-loaded React Router v7 routes (`/login`, `/register`, `/auth/*`, `/mail/*`, `/billing/*`, `/admin/*`), 9 dedicated admin workbenches (Overview with Recharts 14-day trends, Users & Credit/Plan controls, Orders/Packages/Payment Gateways, Plans & Batch Redeem Codes with CSV export, AI Routing & Model Pricing, Privacy Baseline, Storage & Infra, Managed Mail Server with Stalwart v1.2.1 JMAP provisioning/DNS verification/cleanup queue, and Security & Site Policy), 5 blue-team circuit-breaker switches, immutable forensic audit logs, and 10-minute `X-Bryfo-Step-Up` (password/TOTP) re-verification for high-risk mutations.
  - **Internationalization (`en` / `zh-CN`)**: Auto-detects browser language with English (`en`) fallback via `i18next` + `react-aria-components` `<I18nProvider>` + backend `Accept-Language` middleware, localized `Intl` formatting, AI response language directives, bilingual transactional email templates, and lazy-loaded `admin.json` translations kept out of normal users' initial bundle.
  - **Dual-Pool Credits, Dual-Currency Subscriptions & Dual-Track AI/BYOK (C1)**: PostgreSQL `FOR UPDATE` dual-pool wallet (`bonus` expiring buckets first, then permanent `paid` pool), append-only idempotent `credit_ledger`, exact `shopspring/decimal` token-to-credit billing, CNY + USD plan/package pricing with currency-exact proration previews, Redis per-user AI concurrency slots, SHA-256 redeem codes, and encrypted user BYOK AI configs (`user_ai_configs`, rotated by `bryfo rotate-keys`) with forced public-only SSRF protection.
  - **Cloud Storage, SHA-256 Deduplication & On-Demand IMAP Fetch (C2)**: Official `aws-sdk-go-v2/service/s3` object storage backend (Cloudflare R2 / S3 / OSS / Garage / SeaweedFS), cross-user content-addressed SHA-256 deduplication (`blob_objects`), per-plan storage quotas, threshold-based (`>2 MiB` in cloud mode) on-demand streaming IMAP attachment fetch with 7-day ephemeral cache, and periodic two-phase tombstone GC reconciliation.
  - **Multi-Gateway Payments (C3)**: Encrypted gateway configs for Stripe Checkout (USD), EPay, official Alipay, and WeChat Pay V3 (`go-pay/gopay`, CNY), QR/checkout modal with live polling, strict fail-closed callback signature + amount verification + idempotent order fulfillment, Step-Up protected manual fulfill, and local ledger/snapshot refund rollback.
  - **Cloud Open Registration, Personal Privacy Overlay & Tiered IDLE (C4)**: Optional open self-registration with 6-digit email verification codes (`go-mail` transactional SMTP), password reset flow, Cloudflare Turnstile verification, additive personal outbound privacy rules on top of the mandatory site baseline, Valkey-tracked tiered IMAP IDLE connection management, official `prometheus/client_golang` `bryfo_*` metrics, and Tiptap v3 (`3.x`) rich editor upgrade.
- **Security & Auth (M0-M4)**:
  - Global CSRF origin/referer protection middleware and security response headers (`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Content-Security-Policy`).
  - `TRUSTED_PROXIES` reverse-proxy IP parsing and dual-dimension (IP + account) login rate limiting.
  - `OIDC_AUTO_REGISTER` toggle, login-gated linking, OIDC 2FA challenge, and strict `email_verified` enforcement.
  - Valkey-staged TOTP enrollment, replay prevention, one-time recovery codes, live session revocation, admin user management, security audit logs (`GET /api/v1/admin/audit-logs`), and `bryfo rotate-keys` key-ring re-encryption CLI.
- **Mail Experience & Privacy (M1)**:
  - Dynamic full-height HTML email rendering, sanitized `<style>` preservation, case-insensitive `cid:` inline images, thread list pagination, and multi-folder history backfill.
  - Reply All, Forward, CC/BCC, reply attachments, bidirectional IMAP sync (`MOVE`/`EXPUNGE` + flag reconciliation), advanced search syntax, and server-side mail sorting rules.
  - Remote tracker blocking with trusted-sender allowlist & SSRF-safe image proxy, UTM link stripping & external domain warning, RFC 8058 one-click `List-Unsubscribe`, Undo Send buffer, raw `.eml` viewer with SPF/DKIM/DMARC `Authentication-Results`, signatures/send-as aliases, and SimpleLogin/Addy.io alias integration.
- **AI Bidirectional Privacy Filter & RAG Hardening (M2-M3)**:
  - Pure-Go outbound PII/secret detection and bidirectional format-preserving obfuscation / placeholder engine (`backend/internal/privacy`) with streaming SSE tail-buffer unmasking and Tool Calling unmask/remask loop.
  - Configurable `AI_ALLOW_PRIVATE_ENDPOINTS` SSRF guard, `halfvec` HNSW indexes for >2000-dimension embeddings, Valkey-backed classification progress, AI usage logs, and 429 `Retry-After` backoff.
- **Stability, Memory Defense & Operations (M3-M4)**:
  - Streaming IMAP fetch, duplicate-ingest deduplication, `UIDVALIDITY` cleanup, RFC 2177 IDLE renewal & backoff reset, OAuth2 refresh locking, PostgreSQL advisory-locked migrations, and periodic blob/trash GC.
  - Docker Compose `json-file` log rotation (`10m x 3`), container memory limits (`app: 1g`, `postgres: 1536m` + `shm_size: 256m`, `valkey: 512m`), and Valkey `maxmemory 384mb` + AOF auto-rewrite tuning.
  - Production backup & disaster recovery scripts ([scripts/backup.sh](./scripts/backup.sh), [scripts/restore.sh](./scripts/restore.sh)) with `age` encryption, `SHA256SUMS` verification, `--dry-run` preflight, and comprehensive operations manual ([docs/operations.md](./docs/operations.md)).
  - Lightweight Prometheus `/metrics` & `/api/v1/admin/metrics` exporter (`METRICS_TOKEN` Bearer or admin session auth), HTTP latency histogram middleware, and `GET /api/v1/admin/system/status` health dashboard API.
  - GitHub Actions CI (`ci.yml`), multi-arch GHCR release (`release.yml` with SBOM/provenance), monthly `pi-ai` model catalog sync (`sync-models.yml`), and MIT `LICENSE`.

### Fixed
- Sandboxed inline attachments and BIMI SVG responses with `Content-Security-Policy: sandbox` and RFC 5987 safe `Content-Disposition` headers to prevent same-origin stored XSS.
- Fixed SMTP `multipart/alternative` part ordering (`text/plain` before `text/html`) per RFC 2046 section 5.1.4.
- Fixed MCP auth error JSON serialization and missing `ai.classify_progress` SSE subscription.
- Hardened Turnstile single-use token reset during cloud signup, OIDC auto-link protection & `nonce`/cookie state binding, Stripe `$0` portal invoice & currency checks, `settings.Store` in-memory caching with fail-closed kill-switches, `DynamicStore` S3 tombstone cleanup, CSS control-escape & remote tracker sanitization, Workbox `navigateFallbackDenylist` & asset cache guards, and Stalwart/backup/restore verification (`0016`-`0017`).
- Initial self-hosted multi-account webmail baseline built with Go, PostgreSQL (`pgvector`), Valkey (`asynq`), and React 19 / HeroUI v3 / Tailwind v4 (IMAP `IDLE`, incremental UID sync, drafts, attachments, labels, snooze, scheduled send, private thread notes, templates, BIMI/Favicon caching, Web Push, streaming AI sidebar with Tool Calling, hybrid RAG, and `/mcp` server).
