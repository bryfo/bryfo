# Bryfo Workspace, AI & MCP User Guide

This guide covers connecting email accounts, triaging mail with calm reading workflows, searching across messages and attachments, configuring personal AI & bidirectional PII redaction (including 0-credit BYOK), and connecting external AI agents over `/mcp`.

---

## 1. Connecting Mailboxes & Importing Mail

Open **Settings (`⌘K` -> Settings -> Accounts)** or click **Add Account** in the sidebar to connect one or more mailboxes into a unified inbox.

### Connection Methods

| Method | Supported Providers | Notes |
| :--- | :--- | :--- |
| **OAuth 2.0 (`XOAUTH2`)** | Google (`Gmail` / Workspace), Microsoft (`Outlook` / Hotmail / Microsoft 365) | One-click browser authorization when enabled in `/admin/security`. **Required for personal Outlook/Hotmail** (Microsoft retired password & legacy app-password IMAP/SMTP; for M365 work mailboxes, ensure tenant admin enables `Authenticated SMTP`). |
| **Built-In IMAP/SMTP Presets** | `Gmail`, `Outlook / Microsoft 365`, `LarkSuite` *(override hosts to `imap.feishu.cn` / `smtp.feishu.cn` for Feishu CN)*, `QQ Mail` / `Foxmail`, `NetEase 163 Mail` *(override hosts for `126.com` / `yeah.net`)*, `iCloud Mail` | Pre-fills TLS/STARTTLS ports (`993` / `465` / `587`) and `server_saves_sent` behavior. Use an app-specific password or client authorization code (for QQ and NetEase 163/126/yeah, set IMAP sync range to **All**; on NetEase `Unsafe Login`, approve new-IP login in webmail security alerts; on iCloud, authenticate with your primary `@icloud.com` address). |
| **Custom IMAP/SMTP** | Work & independent servers (`imap.exmail.qq.com` / `smtp.exmail.qq.com` for Tencent Exmail, `imap.qiye.aliyun.com` / `smtp.qiye.aliyun.com` for Aliyun QiYe, Fastmail, Proton Bridge on LAN in `self_hosted` with Bridge CA trust, Migadu, Dovecot/Postfix) | Supports implicit `TLS` and `STARTTLS`. Enable `server_saves_sent` on Exmail, Aliyun QiYe, and Fastmail. Outbound connections are protected against SSRF and DNS rebinding by `netguard`. |
| **Managed Domain Mailboxes** | Domains hosted on the instance's Stalwart v1.2.1 control plane | Claim an `@your-domain.example` address directly inside **Add Account** when `self_claim` domains are enabled. In `self_hosted` mode, if external client access is permitted, generate a one-time `AppPassword` via **Reset External Password** (requires Step-Up verification). |

> Step-by-step per-provider setup instructions and error troubleshooting are available at **[docs.bryfo.com/docs/guides/connecting-mail](https://docs.bryfo.com/docs/guides/connecting-mail)** ([中文版](https://docs.bryfo.com/zh/docs/guides/connecting-mail)).

### Per-Account Profiles, Aliases & Archive Import

- **Send-As Aliases & Signatures**: Configure per-account display names, color badges, rich Signatures, `Send-As` aliases, and **Undo Send** delay (`0–30` seconds) under **Settings -> Accounts**.
- **Privacy Relay Aliases**: Connect **SimpleLogin** or **Addy.io** API keys to generate disposable relay aliases directly from the composer.
- **Importing Historical Mail (`POST /api/v1/account/import`)**: Upload `.eml`, `.mbox`, or `.zip` archives (up to `256 MiB` and `2,000` messages per upload) to ingest historical mail with automatic SHA-256 attachment deduplication.

---

## 2. Calm Inbox & Triage Workflows

Bryfo separates high-signal conversations from newsletters, strangers, and low-priority updates so your primary `Inbox` stays quiet.

### First-Time Sender `Screener`
- When enabled in the `Screener` folder (`Settings` or sidebar **Screener**), emails from first-time external senders (not in your prior `Sent` recipients, trusted senders, or allowlist) wait in **Screener** without triggering Web Push notifications or spending AI classification tokens.
- Approve (`Allow`) or reject (`Block`) either the exact address (`alice@example.com`) or the entire domain (`@example.com`).

### `The Feed` (Newsletter Magazine Stream)
- Aggregates approved newsletters and mailing lists (`List-Unsubscribe` headers or AI `newsletters` category) into a distraction-free, scrollable reading view.
- Each issue renders inside a CSP-sandboxed auto-resizing frame with rewritten `cid:` inline images, unread filtering, inline archive, and one-click RFC 8058 **Unsubscribe**.

### `AI Briefs` (Twice-Daily & On-Demand Digests)
- Enable **AI Briefs** in **Settings -> My AI** to receive automated **Morning (`08:00–09:00`)** and **Evening (`18:00–19:00`)** summaries in your local timezone, or click **Generate Brief** at any time inside the **AI Briefs** view.
- Briefs group threads into **Needs Action** vs. **Updates & Reads** (with bidirectional PII masking throughout synthesis) and provide a **One-Click Archive Low-Priority** action that syncs back to upstream IMAP.

### `Awaiting Reply`, Snooze, Undo Send & Subscriptions
- **Follow-Up Reminders (`Awaiting Reply`)**: Set a `1d`, `3d`, or `7d` follow-up reminder when sending an email or from any thread header. If an external reply arrives first, the reminder clears automatically; otherwise, Bryfo bumps the thread back to the top of `Inbox` when due.
- **Snooze & Scheduled Send**: Snooze threads until later today, tomorrow, next week, or a custom timestamp, and schedule outbound drafts to send at an exact future time.
- **Undo Send (`0–30s`)**: Outbound messages are held briefly in a cancellable delivery queue; click **Undo** in the toast banner to reopen the draft before SMTP transmission.
- **Subscription Audit & Bulk Unsubscribe**: Open **Command Palette (`⌘K`) -> Subscriptions** to audit mailing lists by volume and read rate, then run bounded RFC 8058 One-Click unsubscribes (`<= 20` senders at once) with optional one-step archival of past issues.
- **Templates, Rules, Private Notes & Calendar RSVP**:
  - Save reusable reply **Templates** and attach private, local-only **Thread Notes** (never sent over SMTP).
  - Build deterministic server-side **Mail Rules** (or compile them from plain English — see Section 4).
  - Respond to `.ics` calendar invitations inline (`Accept`, `Tentative`, `Decline`) via standard `METHOD:REPLY`.
- **Outer One-Click Verification Code (OTP) Copy**:
  - Thread list rows and `AI Search` hits render a one-click copy pill when the latest inbound message contains a verification code (`4–8` chars, `G-482910`, `482-910`, `4829-1038`). Copying marks unread threads as read without opening detail or clearing batch selections; live unread arrivals (`<= 15m`) surface a non-replayable `mail.otp` toast, and Web Push prepends the code unless `hide_preview` is active. Suppressed automatically in `Spam`, `Trash`, `Promotions`/`Newsletters` threads, and on `DMARC`/`SPF` failures lacking `DKIM=pass`.

---

## 3. Hybrid Search & Query Operators

Press `/` from anywhere in the workspace to focus search. Bryfo combines structured query operators with **Reciprocal Rank Fusion (`k=60`)** across PostgreSQL `pg_trgm` lexical matching and `pgvector` HNSW semantic similarity.

### Structured Search Operators

| Operator | Examples | Behavior |
| :--- | :--- | :--- |
| `from:` | `from:alice@example.com` `from:"Alice Chen"` | Matches sender email address or display name (case-insensitive substring). |
| `to:` | `to:team@example.com` | Matches `To` or `Cc` recipients. |
| `subject:` | `subject:"Q4 Budget"` | Matches message subject line. |
| `has:` | `has:attachment` (`attachments`, `file`, `files`) | Filters threads containing non-inline file attachments. |
| `is:` | `is:unread`, `is:read`, `is:starred`, `is:unstarred` | Filters by read or star state. |
| `after:` | `after:2026-01-01` | Matches threads updated on or after `YYYY-MM-DD` (or RFC 3339 timestamp). |
| `before:` | `before:2026-12-31` | Matches threads updated before `YYYY-MM-DD` (or RFC 3339 timestamp). |
| `"..."` | `"signed master services agreement"` | Preserves multi-word exact phrases alongside operators and semantic terms. |

### Local Attachment Content Indexing
- Non-inline local attachments up to **`2 MiB`** in `.txt`, `.csv`, `.html`, `.docx`, `.xlsx`, `.pptx`, and `.pdf` formats are extracted in pure Go (with `8 MiB` decompression zip-bomb protection and a `4,000`-character per-message cap) so both keyword and semantic searches surface matching documents automatically.

---

## 4. Personal AI, Privacy Shield & 0-Credit BYOK

### Bidirectional PII Redaction & Personal Privacy Overlay
Before any prompt or tool output leaves Bryfo for a cloud LLM:
1. **Mandatory Site Baseline**: Pure-Go validators mask `EMAIL`, `PHONE`, `ID_CARD` (checksum-validated), `BANK_CARD` (Luhn-validated), context-gated `OTP` codes, `SECRET` credentials (API keys, JWTs, PEM blocks, DB URIs), and `IP` addresses.
2. **Personal Privacy Overlay (`Settings -> Personal Privacy`)**: Add your own custom regex rules (e.g., internal project codenames, customer IDs, invoice prefixes) and allowlist entries, and verify masking live in the **Interactive Redaction Sandbox** (`POST /api/v1/privacy/test`) before saving.
3. **Encrypted Session Rehydration**: Placeholders are stored in AES-256-GCM encrypted Valkey session maps (`privacy:sess:*`) and restored in real time via `StreamUnmasker` as tokens stream back to your browser.

### Email Tracking & Link Protection
- Remote tracking pixels and external images are blocked by default; loading images for a message or trusted sender routes requests through Bryfo's `netguard`-hardened `/api/v1/proxy/image` proxy (`SandboxMediaCSP`).
- Outbound clicks strip common tracking parameters (`utm_*`, `fbclid`, `gclid`, `mc_eid`) and warn on deceptive internationalized/mismatched domains.
- PDF attachments render onto an isolated `<canvas>` via a `PDF.js` Web Worker rather than executing active browser plugins.

### Personal Voice, Opt-In Pre-Drafts & Plain-English Rules
- **Personal Writing Style (`Settings -> My AI`)**: Click **Learn from Sent Mail** (`>= 3` sent messages required). Bryfo strips quoted replies and signatures, passes samples through mandatory PII redaction, and extracts a concise tone/structure profile you can inspect and edit at any time.
- **Opt-In Auto Pre-Drafts (`auto_predraft_enabled`)**: Off by default. When enabled, Bryfo pre-drafts voice-matched replies for actionable primary `Inbox` threads strictly as **unsent drafts** (`is_ai_predraft = true` — **never** sent automatically). Review, edit, or discard the banner directly inside `ThreadView`.
- **Plain-English Mail Rules (`Settings -> Rules`)**: Describe a triage rule in natural language (e.g., *"Move receipts from Stripe to Finance and mark them read"*); Bryfo compiles it into a deterministic `MailRuleInput` preview for your confirmation before saving.

### 0-Credit User BYOK (`Settings -> My AI`)
- Switch **AI Mode** from **Site Models** to **Bring Your Own Key (BYOK)** to connect your own OpenAI-compatible HTTPS provider (`api.openai.com`, `openrouter.ai`, Anthropic/Gemini OpenAI-compatible endpoints, etc.).
- BYOK credentials are envelope-encrypted with `KeyRing` (`bryfo rotate-keys` compatible), consume **0 platform credits** in `cloud` mode, and enforce strict public-only `netguard` SSRF validation (`ForcePublicOnly: true`).

---

## 5. Connecting External AI Agents via MCP (`/mcp`)

Bryfo includes a built-in **Streamable HTTP Model Context Protocol (MCP)** server (`bryfo-mail` `v0.2.0`) at `/mcp`.

### 1. Issue a Scoped Token
1. Open **Settings -> MCP** and click **Create Token** (requires `X-Bryfo-Step-Up` verification via password or TOTP).
2. Choose a **Permission Scope**, optional **Allowed Mail Accounts** subset, **Expiration**, and **Apply Outbound Privacy Filter** (recommended `ON`).
3. Copy the generated JSON configuration into Claude Desktop, Claude Code, Cursor, Codex, or any Streamable HTTP MCP client:

```json
{
  "mcpServers": {
    "bryfo": {
      "url": "https://mail.example.com/mcp",
      "headers": {
        "Authorization": "Bearer <YOUR_BRYFO_TOKEN>"
      }
    }
  }
}
```

### 2. Permission Scopes & Human-in-the-Loop Approval

| Scope | Read / Search | Create Drafts | Mutate / Send (`send_email`, `archive_thread`, `trash_thread`, etc.) |
| :--- | :--- | :--- | :--- |
| `read_only` | Allowed | Blocked | Blocked |
| `draft_only` | Allowed | Allowed | Blocked |
| `confirm_write` *(Recommended)* | Allowed | Allowed | Queues a pending action in **MCP Approvals** (`MCPApprovalModal`) for explicit human **Approve / Reject** in the web UI |
| `full` | Allowed | Allowed | Executes immediately within allowed accounts |

> All email subjects, sender names, and bodies returned over `/mcp` are wrapped in `<untrusted_email_content>` delimiters to defend your agent against indirect prompt injection.

### 3. Available `bryfo-mail` Tools (12 Tools)

| Category | Tools |
| :--- | :--- |
| **Discovery & Search** | `list_accounts`, `list_threads`, `search_emails`, `get_thread` |
| **Drafting & Sending** | `create_draft`, `send_email` |
| **Triage & Organization** | `apply_label`, `mark_read`, `archive_thread`, `snooze_thread`, `trash_thread`, `delete_thread` |

---

## 6. Appearance, Accessibility, Notifications & Shortcuts

- **5 Theme Skins × 3 Color Modes**: Switch between `High Contrast` (default, WCAG AAA with crisp `1.5px` borders), `Default`, `Glass`, `Mouve`, and `Brutalism` across `Light`, `Dark`, and `System` modes (`⌘K` -> Theme, or sidebar theme switcher).
- **Languages**: English (`en`, default) and Simplified Chinese (`zh-CN`).
- **Offline PWA & VAPID Web Push**: Install Bryfo as a desktop or mobile PWA (on iOS/iPadOS Safari, tap **Share -> Add to Home Screen** first to unlock Web Push); configure per-device notifications, `hide_preview` lock-screen masking, and timezone-aware quiet hours in **Settings -> Security / Notifications** (on Brave, enable *"Use Google services for push messaging"* in `brave://settings/privacy`).
- **Passkeys (WebAuthn)**: Add Touch ID, Face ID, Windows Hello, or hardware security keys in **Account Center -> Profile & Security** for passwordless sign-in and one-touch Step-Up verification. Deleted passkeys automatically sync removal to compatible password managers via WebAuthn Signal API (`404 PASSKEY_NOT_FOUND`).
- **Bryfo Unified Native Client (`client/` — Linux, macOS, Windows, Android, iOS)**: Download native desktop installers (`desktop-release.yml`: Linux `gzip` AppImage / `.deb` / `.tar.gz`, macOS universal `.dmg`/`.zip`, Windows Inno Setup installer / portable `.zip`) or Android APKs/AABs (`android-release.yml`, `dev.bryfo.mobile`, `minSdk 26`) from GitHub Releases to manage **Bryfo Cloud**, **Self-Hosted** servers (with browser PKCE sign-in and per-host self-signed cert pinning), and an offline zero-Redis **Local SQLite** workspace side-by-side. Includes 5-skin `DESIGN.md` theming, desktop tray hibernation, Android `WorkManager` background sync with one-click OTP copy notifications, one-click Web → Local migration, and Android 14+ Passkeys (when your server hosts `/.well-known/assetlinks.json`).
- **Web → Local One-Click Migration**: In **Account Center -> Data & Privacy**, export either a lightweight `config_only` bundle or a `full` offline `.zip` archive (optionally encrypting mailbox/AI keys into `credentials_vault.json` with a `>= 12`-char temporary passphrase). Restore it into your Local workspace from **Settings -> Accounts → Import / Migrate from Web** or the Desktop Migration modal.
- **GDPR Data Export & Account Deletion**: Export a complete portable `.zip` archive of your profile, settings, rules, notes, and `.eml` messages (`GET /api/v1/account/export` or `POST /api/v1/account/export`), or permanently erase your account (`POST /api/v1/auth/account/delete`) with Step-Up verification.

### Keyboard Shortcuts Reference

Press `?` anywhere outside text inputs to open the in-app shortcuts cheat sheet:

| Shortcut | Action |
| :--- | :--- |
| `⌘ K` / `Ctrl K` | Open Command Palette (jump to folders, accounts, settings, actions, or skins) |
| `⌘ J` / `Ctrl J` | Toggle AI Assistant Sidebar |
| `⌘ B` / `Ctrl B` | Collapse / expand left navigation sidebar |
| `C` | Compose new message |
| `/` | Focus hybrid search bar |
| `J` / `K` | Select next / previous thread in list |
| `E` | Archive selected thread |
| `S` | Star / unstar selected thread |
| `⌘ ↵` / `Ctrl ↵` | Send message or reply from composer |
| `?` | Open keyboard shortcuts reference |
