# Managed Mail Server API Contract (Rev 2)

## Common Rules

This contract inherits session cookies (`bryfo_session`), CSRF validation, `X-Bryfo-Step-Up` elevation, and the uniform `{ "code", "error", "details" }` JSON error envelope from [Bryfo API Reference](./API.md). Admin endpoints require `role = 'admin'`; user endpoints require an active authenticated session, and all mailboxes and operations are strictly scoped to the caller's `user_id` (other users' resources return `404 NOT_FOUND`). Every admin mutation (including connection tests and DNS re-verification) requires `X-Bryfo-Step-Up` and writes a redacted forensic audit entry. User external password resets and mailbox deletion also require `X-Bryfo-Step-Up`.

All responses across this subsystem emit `Cache-Control: no-store` (including error responses). Upstream management credentials are accepted only through designated input fields and never echoed back. One-time external client passwords appear solely in successful `reset-client-password` responses. Responses, polling payloads, SSE events, logs, and audit entries must redact upstream secrets, private keys, raw upstream error payloads, and internal network details. Administrators reading `/config` may view the configured endpoints and service account identifier.

Identifiers use UUID strings, timestamps use UTC RFC 3339 strings, and JSON properties use `snake_case`. In the TypeScript definitions below, `?` denotes optional fields and `| null` denotes nullable JSON fields. Empty slices always serialize as `[]`. `PATCH` endpoints apply only supplied fields, and `null` is accepted only where explicitly typed as nullable. Mutating routes reject unknown JSON fields (`DisallowUnknownFields`).

---

## Routes

### Admin Endpoints (`/api/v1/admin/mailserver`)

| Method & Relative Path | Step-Up | Request | Success Response |
| --- | --- | --- | --- |
| `GET /config` | No | — | `200 ConfigResponse` |
| `PUT /config` | Yes | `ConfigInput` | `200 ConfigResponse` |
| `POST /test` | Yes | `{ config?: ConfigInput }` | `200 ConnectionTest` |
| `GET /domains` | No | `limit?, offset?` | `200 Page<Domain>` |
| `POST /domains` | Yes | `DomainCreate` | `202 OperationAccepted` |
| `PATCH /domains/{id}` | Yes | `DomainPatch` | `200 Domain` |
| `DELETE /domains/{id}` | Yes | — | `202 OperationAccepted` |
| `POST /domains/{id}/verify-dns` | Yes | — | `200 Domain` |
| `GET /mailboxes` | No | `limit?, offset?, domain_id?, user_id?, status?, q?` | `200 Page<AdminMailbox>` |
| `POST /mailboxes` | Yes | `MailboxAssign` | `202 OperationAccepted` |
| `PATCH /mailboxes/{id}` | Yes | `MailboxPatch` | `202 OperationAccepted` |
| `DELETE /mailboxes/{id}` | Yes | — | `202 OperationAccepted` |
| `GET /cleanup-tasks` | No | `limit?, offset?, status?, kind?` | `200 Page<Operation>` |
| `GET /cleanup-tasks/{id}` | No | — | `200 Operation` |

`q` performs case-insensitive substring matching on email addresses. Pagination defaults to `limit = 50` (`1–100`) and `offset = 0`; `next_offset = null` indicates the final page. Lists sort by `created_at DESC, id DESC`.

### User Endpoints (`/api/v1/mailserver`)

| Method & Relative Path | Step-Up | Request | Success Response |
| --- | --- | --- | --- |
| `GET /claimable-domains` | No | — | `200 ClaimableDomainsResponse` |
| `POST /claim` | No | `MailboxClaim` | `202 OperationAccepted` |
| `POST /mailboxes/{id}/reset-client-password` | Yes | — | `200 ClientPasswordResponse` |
| `DELETE /mailboxes/{id}` | Yes | — | `202 OperationAccepted` |
| `GET /cleanup-tasks/{id}` | No | — | `200 Operation` |

`{id}` is the managed mailbox UUID (`managed_mailboxes.id`), exposed on `GET /api/v1/accounts` via `managed_mailbox.id`. Users can poll operations initiated by or targeting their account even after the mailbox row has been removed. Once a user is disabled or deleted, remote cleanup tasks are tracked exclusively through the admin console.

---

## Configuration & Capabilities

```ts
type UUID = string;
type Timestamp = string;
type Port = number;
type Mode = "cloud" | "self_hosted";
type AllocationMode = "admin_only" | "self_claim";
type PlanID = string; // lowercase plan slug matching ^[a-z0-9][a-z0-9_-]{0,63}$ (e.g. "free" | "pro" | "ultra" or custom plan)
type DomainStatus = "provisioning" | "active" | "deleting" | "failed";
type DKIMAlgorithm = "ed25519" | "rsa2048";

interface Capabilities {
  mode: Mode;
  enabled: boolean;
  external_client_allowed: boolean;
}

interface Endpoint {
  host: string;
  port: Port;
  security: "tls" | "starttls";
  tls_server_name?: string;
}

interface ExternalEndpoint {
  host: string;
  port: Port;
  security: "tls" | "starttls";
}

interface ExternalClientSettings {
  imap: ExternalEndpoint;
  smtp: ExternalEndpoint;
}

interface Config {
  enabled: boolean;
  provider_kind: "sidecar" | "external";
  public_hostname: string;
  public_ipv4?: string;
  public_ipv6?: string;
  jmap_base_url: string;
  jmap_auth: "basic" | "bearer";
  admin_username: string | null;
  internal_imap: Endpoint;
  internal_smtp: Endpoint;
  external_client: ExternalClientSettings | null;
}

interface ConfigInput extends Config {
  admin_secret?: string;
}

interface ConfigResponse {
  capabilities: Capabilities;
  provider_id: UUID | null;
  config: Config | null;
  admin_secret_set: boolean;
}

interface ConnectionTest {
  checks: Array<{
    service: "jmap" | "imap" | "smtp";
    status: "pass" | "fail" | "skipped";
    duration_ms: number | null;
    code?: string;
  }>;
}
```

- `PUT /config` replaces the configuration atomically. The upstream admin password or Bearer API key is passed via `admin_secret`. A fresh `admin_secret` is mandatory on initial setup or whenever changing the JMAP origin, authentication scheme, or `admin_username`; updating other fields against the same endpoint may omit `admin_secret`. Empty strings, `null`, and masked placeholder strings are rejected. `basic` requires a non-empty `admin_username`; `bearer` requires `admin_username: null`. Rebinding to a different Stalwart instance while active managed resources or unfinished operations exist returns `409 MAILSERVER_PROVIDER_IN_USE`.
- `POST /test` with `{}` probes the saved configuration; passing `{ config }` validates and probes the unsaved draft without writing to PostgreSQL, creating mailboxes, or sending mail. Valid probe requests return HTTP `200` with per-service pass/fail details in `checks`.
- In `cloud` mode, `external_client_allowed` is unconditionally `false` and `external_client` must be `null`. In `self_hosted` mode with the mailserver enabled and external endpoints configured, instance-wide `external_client_allowed` becomes `true`; individual mailboxes must also set `external_client_enabled = true` before issuing an `AppPassword`.

---

## Domains & DNS Verification

```ts
interface Page<T> {
  items: T[];
  next_offset: number | null;
}

interface DomainPolicy {
  allocation_mode: AllocationMode;
  min_plan_id: PlanID;
  max_mailboxes_per_user: number;
  default_quota_bytes: number;
  custom_reserved_localparts: string[];
  is_active: boolean;
}

interface DomainCreate extends Partial<DomainPolicy> {
  domain: string;
  dkim_algorithm?: DKIMAlgorithm;
}

type DomainPatch = Partial<DomainPolicy>;

interface DNSRecord {
  purpose: "ownership" | "mx" | "spf" | "dkim" | "dmarc";
  name: string;
  type: "TXT" | "MX";
  expected: string;
  found: string[];
  status: "unchecked" | "pass" | "missing" | "mismatch" | "error";
}

interface Domain extends DomainPolicy {
  id: UUID;
  domain: string;
  status: DomainStatus;
  dkim_algorithm: DKIMAlgorithm;
  dkim_selector: string;
  dns_verified: boolean;
  dns_verified_at: Timestamp | null;
  dns_checked_at: Timestamp | null;
  dns_records: DNSRecord[];
  created_at: Timestamp;
  updated_at: Timestamp;
}

interface ClaimableDomain {
  id: UUID;
  domain: string;
  allocation_mode: "self_claim";
  min_plan_id: PlanID;
  max_mailboxes_per_user: number;
  claimed_count: number;
  dns_verified: boolean;
  claim_allowed: boolean;
  claim_block_reason:
    | "PLAN_REQUIRED"
    | "MANAGED_MAILBOX_LIMIT_REACHED"
    | "ACCOUNT_QUOTA_EXCEEDED"
    | "DOMAIN_NOT_VERIFIED"
    | "GRACE_PERIOD_READ_ONLY"
    | null;
  reserved_localparts: string[];
}

interface ClaimableDomainsResponse {
  capabilities: Capabilities;
  domains: ClaimableDomain[];
}
```

- Newly created domains normalize to lowercase ASCII / IDNA and default to `allocation_mode = "admin_only"`, `min_plan_id = "pro"`, `max_mailboxes_per_user = 1`, `default_quota_bytes = 1073741824` (`1 GiB`), `dkim_algorithm = "ed25519"`, `custom_reserved_localparts = []`, and `is_active = true`. Passing `allocation_mode = "self_claim"` at creation time returns `409 DOMAIN_NOT_VERIFIED` — DNS verification must pass first. `domain`, `dkim_algorithm`, and `dkim_selector` are immutable once created. `max_mailboxes_per_user` must be in `1–50` and `default_quota_bytes` must be a positive integer.
- `POST /domains/{id}/verify-dns` checks `_bryfo-verify.<domain>` TXT, `MX`, a single valid `SPF` record, `DKIM` (reassembling 255-byte TXT chunks), and a single valid `DMARC` record. Live verification state is exposed via `dns_verified` (distinct from the most recent passing timestamp `dns_verified_at`). Deleting a domain while managed mailboxes, unfinished operations, or non-Bryfo upstream references exist returns `409 DOMAIN_IN_USE`.
- `GET /claimable-domains` returns active `self_claim` domains even when the caller is blocked by plan tier or quota so the UI can explain `claim_block_reason` clearly. When the mailserver subsystem is disabled, it returns `200` with `domains: []`. Plan-tier checks evaluate effective plan `sort_order` when `BILLING_ENABLED=true` and are skipped in unbilled `self_hosted` mode; per-domain and total-account slot caps apply in both modes.

---

## Mailboxes, Workspace Accounts & External Passwords

```ts
type MailboxStatus = "provisioning" | "active" | "suspended" | "deleting" | "failed";
type SendDisabledReason = "admin_suspended" | "user_disabled" | "plan_downgrade";

interface MailboxClaim {
  domain_id: UUID;
  localpart: string;
  display_name?: string;
  color_hex?: string;
}

interface MailboxAssign extends MailboxClaim {
  user_id: UUID;
  quota_bytes?: number;
  external_client_enabled?: boolean;
}

interface MailboxPatch {
  quota_bytes?: number;
  suspended?: boolean;
  external_client_enabled?: boolean;
}

interface ManagedMailbox {
  id: UUID;
  domain_id: UUID;
  mail_account_id: UUID | null;
  localpart: string;
  email: string;
  quota_bytes: number;
  status: MailboxStatus;
  send_disabled_reasons: SendDisabledReason[];
  external_client_allowed: boolean;
  external_client_enabled: boolean;
  created_by: "admin" | "self_claim";
  created_at: Timestamp;
  updated_at: Timestamp;
}

interface AdminMailbox extends ManagedMailbox {
  user_id: UUID;
  user_email?: string;
}

interface ClientPasswordResponse {
  mailbox_id: UUID;
  username: string;
  password: string;
  imap: ExternalEndpoint;
  smtp: ExternalEndpoint;
}
```

Admin assignment (`POST /admin/mailserver/mailboxes`) may allocate reserved prefixes while still respecting total user account slots and per-domain caps. Per-mailbox `external_client_enabled` defaults to `false` and requires instance-wide `external_client_allowed = true`. `POST /mailboxes/{id}/reset-client-password` requires `status = "active"` and external access enabled, revoking any prior external app password upstream before returning a fresh one-time `AppPassword`.

| `status` | Runtime Behavior |
| --- | --- |
| `provisioning` | Address and quota slot reserved locally; upstream JMAP principal creation/reconciliation in progress. |
| `active` | Normal IMAP sync and inbound delivery; outbound SMTP is blocked if `send_disabled_reasons` is non-empty. |
| `suspended` | Suspended by admin or user containment; local sync and outbound send are blocked while upstream state reconciles via durable operation. |
| `deleting` | Local reads/writes blocked immediately; upstream principal teardown queued in durable cleanup worker. |
| `failed` | Provisioning or reconciliation failed; address and slot reservation remain held until upstream ownership is resolved. |

### `/api/v1/accounts` Compatibility Rules

- The `Account` DTO includes `is_managed: boolean` and `managed_mailbox: ManagedMailbox | null`.
- Standard `PATCH /api/v1/accounts/{id}` on a managed account permits updating only `display_name`, `color_hex`, and user-initiated `paused` (unpausing `paused: false` is rejected while admin/user/billing suspension is active); mutating `password`, `server_saves_sent`, `username`, `auth_type`, `is_managed`, email address, or IMAP/SMTP endpoint fields returns `409 MANAGED_ACCOUNT_FIELD_READ_ONLY`.
- `PATCH /api/v1/accounts/{id}/profile` may update signatures and undo-send delay; `send_as_aliases` on managed accounts accepts only upstream-authorized addresses.
- Calling `DELETE /api/v1/accounts/{id}` on a managed account returns `409 MANAGED_MAILBOX_RELEASE_REQUIRED` (use `DELETE /api/v1/mailserver/mailboxes/{id}` instead). OAuth callbacks colliding with a managed mailbox or active reservation redirect (`302`) to `/?oauth_error=MANAGED_ACCOUNT_CONFLICT`.

---

## Durable Operations & Polling

```ts
type OperationStatus = "pending" | "running" | "retrying" | "succeeded" | "failed" | "superseded";

type OperationKind =
  | "domain_create"
  | "domain_delete"
  | "account_provision"
  | "account_update"
  | "account_suspend"
  | "account_restore"
  | "account_destroy"
  | "credential_revoke"
  | "orphan_reconcile";

interface OperationAccepted {
  operation_id: UUID;
  status_url: string;
  domain_id: UUID | null;
  mailbox_id: UUID | null;
}

interface Operation extends OperationAccepted {
  kind: OperationKind;
  status: OperationStatus;
  mail_account_id: UUID | null;
  attempts: number;
  next_retry_at: Timestamp | null;
  error_code: string | null;
  created_at: Timestamp;
  updated_at: Timestamp;
}
```

- HTTP `202 Accepted` confirms durable PostgreSQL persistence; both the `Location` header and JSON `status_url` point to the corresponding same-origin `cleanup-tasks/{id}` route.
- `POST /domains`, `POST /mailboxes`, and `POST /claim` honor `Idempotency-Key` (`1–128` ASCII characters matching `[A-Za-z0-9._-]`); replaying the same key with an identical normalized payload returns the existing `202` operation, while differing payloads under the same key return `409 IDEMPOTENCY_CONFLICT`.
- Clients poll `status_url` starting at `2s` with progressive backoff: `pending`, `running`, and `retrying` are non-terminal; `succeeded`, `failed`, and `superseded` are terminal.

---

## Error Codes

All errors use the standard Bryfo `{ "code": string, "error": string, "details"?: object }` envelope:

| HTTP | `code` | Trigger Condition & Optional `details` |
| --- | --- | --- |
| 400 | `VALIDATION_ERROR` | Invalid field value, endpoint format, UUID, enum, or unknown JSON property (`field?`). |
| 400 | `INVALID_LOCALPART` | Localpart violates syntax rules (`field: "localpart"`). |
| 400 | `MANAGED_MAILBOX_RESERVED` | Self-claim localpart matches a reserved prefix (`field: "localpart"`). |
| 400 | `MAILSERVER_CREDENTIAL_REQUIRED` | Missing `admin_secret` on initial setup or auth/origin rebinding (`field: "admin_secret"`). |
| 400 | `MAILSERVER_ENDPOINT_BLOCKED` | Endpoint, DNS resolution, TLS identity, or JMAP discovery origin violates `netguard` policy (`field?`). |
| 401 | `UNAUTHORIZED` | Missing or expired session. |
| 403 | `FORBIDDEN` | Caller lacks required admin role. |
| 403 | `STEP_UP_REQUIRED` | Protected mutation lacks a valid `X-Bryfo-Step-Up` token. |
| 403 | `PLAN_REQUIRED` | User's active plan does not meet domain `min_plan_id` (`min_plan_id?`). |
| 403 | `GRACE_PERIOD_READ_ONLY` | Self-claim blocked during subscription delinquency grace period. |
| 403 | `ACCOUNT_QUOTA_EXCEEDED` | User's total connected mailbox slot limit reached (`limit?`). |
| 403 | `EXTERNAL_CLIENT_NOT_ALLOWED` | Deployment mode or mailbox policy forbids external IMAP/SMTP passwords. |
| 403 | `MANAGED_MAILBOX_SEND_DISABLED` | Outbound send disabled on this managed mailbox (`send_disabled_reasons?`). |
| 404 | `NOT_FOUND` | Resource does not exist or belongs to another user. |
| 409 | `MANAGED_MAILBOX_RELEASE_REQUIRED` | Standard account `DELETE` called on a managed mailbox. |
| 409 | `MANAGED_ACCOUNT_CONFLICT` | OAuth or manual account addition collides with a managed mailbox address. |
| 409 | `MANAGED_ACCOUNT_FIELD_READ_ONLY` | Attempted write to a read-only managed account field (`field?`). |
| 409 | `MANAGED_MAILBOX_STATE_CONFLICT` | Current mailbox state or operation version disallows the transition (`status?`). |
| 409 | `MANAGED_MAILBOX_LIMIT_REACHED` | Per-domain per-user mailbox limit reached (`limit?`, `claimed_count?`). |
| 409 | `ADDRESS_UNAVAILABLE` | Address already exists, is reserved, or collides with an upstream Stalwart principal. |
| 409 | `DOMAIN_UNAVAILABLE` | Domain already exists, is inactive, or is not open for `self_claim`. |
| 409 | `DOMAIN_NOT_VERIFIED` | Domain DNS verification has not passed or is stale. |
| 409 | `DOMAIN_IN_USE` | Domain still has mailboxes, pending operations, or non-Bryfo upstream references. |
| 409 | `MAILSERVER_PROVIDER_IN_USE` | Switching Stalwart instances would orphan existing managed domains, mailboxes, or tasks. |
| 409 | `IDEMPOTENCY_CONFLICT` | `Idempotency-Key` reused with a different request payload. |
| 429 | `RATE_LIMITED` | Endpoint rate limit exceeded. |
| 502 | `MAILSERVER_UPSTREAM_ERROR` | Upstream Stalwart JMAP server rejected the request or returned an unexpected error. |
| 503 | `EMERGENCY_READ_ONLY` | Instance-wide emergency read-only circuit breaker is active. |
| 503 | `MAILSERVER_DISABLED` | Managed mailserver subsystem is disabled. |
| 503 | `MAILSERVER_UNAVAILABLE` | Upstream management endpoint is temporarily unreachable. |
| 500 | `INTERNAL_ERROR` | Unexpected server error. |

---

## Shared Localpart Validation & Test Vectors

Only full-string ASCII matches (`1–64` characters) without consecutive dots (`..`) are valid (frontend validators must also reject trailing newlines `\n`):

```regex
^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$
```

Built-in `self_claim` reserved prefixes (`startsWith` matching): `abuse`, `postmaster`, `mailer-daemon`, `root`, `admin`, `webmaster`, `hostmaster`, `noc`, `security`, `noreply`, `no-reply`, `system`, `support`, `billing`, `sales`, `info`, `contact`, `legal`, `privacy`, `dmarc`, `tlsrpt`, `autoconfig`, `autodiscover`, `bryfo`, merged with per-domain `custom_reserved_localparts` and exposed via `reserved_localparts`.

| Input | Self-Claim Outcome |
| --- | --- |
| `a`, `hi`, `a.b`, `a_b`, `a-b`, `x9`, 64 × `a` | Valid syntax |
| `""`, 65 × `a`, `a..b`, `.ab`, `ab.`, `-ab`, `ab_`, `a+b`, `A`, non-ASCII, `" hi"`, `"hi "`, `"hi\n"` | `INVALID_LOCALPART` |
| `admin`, `admin-team`, `abuse2`, `noreply`, `no-reply` | `MANAGED_MAILBOX_RESERVED` |
| `team1` (when domain custom reserved list includes `team`) | `MANAGED_MAILBOX_RESERVED` |
| `hi` (when upstream Stalwart already owns principal `hi@...`) | `ADDRESS_UNAVAILABLE` |
