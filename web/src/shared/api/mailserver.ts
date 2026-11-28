import { apiRequest } from '@/lib/api/client';

export type MailServerMode = 'cloud' | 'self_hosted';
export type AllocationMode = 'admin_only' | 'self_claim';
export type PlanID = 'free' | 'pro' | 'ultra' | (string & {});
export type DKIMAlgorithm = 'ed25519' | 'rsa2048';
export type DomainStatus = 'provisioning' | 'active' | 'deleting' | 'failed';
export type MailboxStatus = 'provisioning' | 'active' | 'suspended' | 'deleting' | 'failed';
export type SendDisabledReason =
  | 'admin_suspended'
  | 'user_disabled'
  | 'plan_downgrade'
  | 'domain_unverified'
  | 'domain_inactive'
  | (string & {});
export type OperationStatus =
  | 'pending'
  | 'running'
  | 'retrying'
  | 'succeeded'
  | 'failed'
  | 'superseded';
export type OperationKind =
  | 'domain_create'
  | 'domain_delete'
  | 'account_provision'
  | 'account_update'
  | 'account_suspend'
  | 'account_restore'
  | 'account_destroy'
  | 'credential_revoke'
  | 'orphan_reconcile';

export interface Capabilities {
  mode: MailServerMode;
  enabled: boolean;
  external_client_allowed: boolean;
}

export interface MailServerEndpoint {
  host: string;
  port: number;
  security: 'tls' | 'starttls' | 'none';
  tls_server_name?: string;
}

export interface ExternalEndpoint {
  host: string;
  port: number;
  security: 'tls' | 'starttls' | 'none';
}

export interface ExternalClientSettings {
  imap: ExternalEndpoint;
  smtp: ExternalEndpoint;
}

export interface MailServerConfig {
  enabled: boolean;
  provider_kind: 'sidecar' | 'external';
  public_hostname: string;
  public_ipv4?: string;
  public_ipv6?: string;
  jmap_base_url: string;
  jmap_auth: 'basic' | 'bearer';
  admin_username: string | null;
  internal_imap: MailServerEndpoint;
  internal_smtp: MailServerEndpoint;
  external_client: ExternalClientSettings | null;
}

export interface MailServerConfigInput extends MailServerConfig {
  admin_secret?: string;
}

export interface MailServerConfigResponse {
  capabilities: Capabilities;
  provider_id: string | null;
  config: MailServerConfig | null;
  admin_secret_set: boolean;
}

export interface ConnectionCheck {
  service: 'jmap' | 'imap' | 'smtp';
  status: 'pass' | 'fail' | 'skipped';
  duration_ms: number | null;
  code?: string;
}

export interface ConnectionTestResponse {
  checks: ConnectionCheck[];
}

export interface Page<T> {
  items: T[];
  next_offset: number | null;
}

export interface DNSRecord {
  purpose: 'ownership' | 'mx' | 'spf' | 'dkim' | 'dmarc';
  name: string;
  type: 'TXT' | 'MX';
  expected: string;
  found: string[];
  status: 'unchecked' | 'pass' | 'missing' | 'mismatch' | 'error';
}

export interface DomainPolicy {
  allocation_mode: AllocationMode;
  min_plan_id: PlanID;
  max_mailboxes_per_user: number;
  default_quota_bytes: number;
  custom_reserved_localparts: string[];
  is_active: boolean;
}

export interface MailServerDomain extends DomainPolicy {
  id: string;
  domain: string;
  status?: DomainStatus;
  dkim_algorithm: DKIMAlgorithm;
  dkim_selector: string;
  dns_verified: boolean;
  dns_verified_at: string | null;
  dns_checked_at: string | null;
  dns_records: DNSRecord[];
  created_at: string;
  updated_at: string;
}

export interface DomainCreateInput extends Partial<DomainPolicy> {
  domain: string;
  dkim_algorithm?: DKIMAlgorithm;
}

export type DomainPatchInput = Partial<DomainPolicy>;

export type ClaimBlockReason =
  | 'PLAN_REQUIRED'
  | 'MANAGED_MAILBOX_LIMIT_REACHED'
  | 'ACCOUNT_QUOTA_EXCEEDED'
  | 'DOMAIN_NOT_VERIFIED'
  | 'GRACE_PERIOD_READ_ONLY';

export interface ClaimableDomain {
  id: string;
  domain: string;
  allocation_mode: 'self_claim';
  min_plan_id: PlanID;
  max_mailboxes_per_user: number;
  claimed_count: number;
  dns_verified: boolean;
  claim_allowed: boolean;
  claim_block_reason: ClaimBlockReason | null;
  reserved_localparts: string[];
}

export interface ClaimableDomainsResponse {
  capabilities: Capabilities;
  domains: ClaimableDomain[];
}

export interface ManagedMailbox {
  id: string;
  domain_id: string;
  mail_account_id: string | null;
  localpart: string;
  email: string;
  quota_bytes: number;
  status: MailboxStatus;
  send_disabled_reasons: SendDisabledReason[];
  external_client_allowed: boolean;
  external_client_enabled: boolean;
  created_by: 'admin' | 'self_claim';
  created_at: string;
  updated_at: string;
}

export interface AdminMailbox extends ManagedMailbox {
  user_id: string;
  user_email?: string;
}

export interface MailboxClaimInput {
  domain_id: string;
  localpart: string;
  display_name?: string;
  color_hex?: string;
}

export interface MailboxAssignInput extends MailboxClaimInput {
  user_id: string;
  quota_bytes?: number;
  external_client_enabled?: boolean;
}

export interface MailboxPatchInput {
  quota_bytes?: number;
  suspended?: boolean;
  external_client_enabled?: boolean;
}

export interface ClientPasswordResponse {
  mailbox_id: string;
  username: string;
  password: string;
  imap: ExternalEndpoint;
  smtp: ExternalEndpoint;
}

export interface OperationAccepted {
  operation_id: string;
  status_url: string;
  domain_id: string | null;
  mailbox_id: string | null;
}

export interface MailServerOperation extends OperationAccepted {
  kind: OperationKind;
  status: OperationStatus;
  mail_account_id: string | null;
  email?: string;
  stalwart_object_id?: string;
  attempts: number;
  next_retry_at: string | null;
  error_code: string | null;
  last_error?: string | null;
  created_at: string;
  updated_at: string;
}

const LOCALPART_RE = /^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$/;

/**
 * Validates a mailbox localpart according to the shared Rev 2 API contract:
 * - 1-64 lowercase ASCII characters matching ^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$
 * - Explicitly rejects consecutive dots (`..`), whitespace, and trailing newlines.
 */
export function isValidLocalpart(value: string): boolean {
  if (value.length < 1 || value.length > 64) return false;
  if (value.includes('..') || /[\r\n\t ]/.test(value)) return false;
  const m = LOCALPART_RE.exec(value);
  return m !== null && m[0].length === value.length;
}

/** Checks startsWith semantics against a domain's reserved_localparts list. */
export function isReservedLocalpart(localpart: string, reservedPrefixes: string[]): boolean {
  for (const prefix of reservedPrefixes) {
    if (prefix && localpart.startsWith(prefix)) {
      return true;
    }
  }
  return false;
}

export function isTerminalOperationStatus(status: OperationStatus): boolean {
  return status === 'succeeded' || status === 'failed' || status === 'superseded';
}

function normalizeStatusPath(statusUrl: string): string {
  if (statusUrl.startsWith('/api/v1/')) {
    return statusUrl.slice('/api/v1'.length);
  }
  return statusUrl.startsWith('/') ? statusUrl : `/${statusUrl}`;
}

export async function pollMailServerOperation(
  statusUrl: string,
  options?: { maxAttempts?: number; initialDelayMs?: number; signal?: AbortSignal },
): Promise<MailServerOperation> {
  const path = normalizeStatusPath(statusUrl);
  const maxAttempts = options?.maxAttempts ?? 20;
  let delayMs = options?.initialDelayMs ?? 800;

  let latest = await apiRequest<MailServerOperation>(path);
  for (let i = 0; i < maxAttempts && !isTerminalOperationStatus(latest.status); i++) {
    if (options?.signal?.aborted) {
      return latest;
    }
    await new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, delayMs);
      options?.signal?.addEventListener(
        'abort',
        () => {
          clearTimeout(timer);
          resolve();
        },
        { once: true },
      );
    });
    if (options?.signal?.aborted) {
      return latest;
    }
    latest = await apiRequest<MailServerOperation>(path);
    delayMs = Math.min(delayMs + 400, 3000);
  }
  return latest;
}

function buildQuery(params: Record<string, string | number | undefined | null>): string {
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && String(v).trim() !== '') {
      qs.set(k, String(v).trim());
    }
  }
  const s = qs.toString();
  return s ? `?${s}` : '';
}

function makeIdempotencyHeader(key?: string): Record<string, string> | undefined {
  if (!key) return undefined;
  return { 'Idempotency-Key': key };
}

export const mailserverApi = {
  // --- Admin ---
  adminGetConfig: () => apiRequest<MailServerConfigResponse>('/admin/mailserver/config'),
  adminSaveConfig: (payload: MailServerConfigInput) =>
    apiRequest<MailServerConfigResponse>('/admin/mailserver/config', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  adminTestConnection: (config?: MailServerConfigInput) =>
    apiRequest<ConnectionTestResponse>('/admin/mailserver/test', {
      method: 'POST',
      body: JSON.stringify(config ? { config } : {}),
    }),

  adminListDomains: (params?: { limit?: number; offset?: number }) =>
    apiRequest<Page<MailServerDomain>>(
      `/admin/mailserver/domains${buildQuery({ limit: params?.limit, offset: params?.offset })}`,
    ),
  adminCreateDomain: (payload: DomainCreateInput, idempotencyKey?: string) =>
    apiRequest<OperationAccepted>('/admin/mailserver/domains', {
      method: 'POST',
      headers: makeIdempotencyHeader(idempotencyKey),
      body: JSON.stringify(payload),
    }),
  adminPatchDomain: (id: string, payload: DomainPatchInput) =>
    apiRequest<MailServerDomain>(`/admin/mailserver/domains/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  adminDeleteDomain: (id: string) =>
    apiRequest<OperationAccepted>(`/admin/mailserver/domains/${id}`, {
      method: 'DELETE',
    }),
  adminVerifyDomainDNS: (id: string) =>
    apiRequest<MailServerDomain>(`/admin/mailserver/domains/${id}/verify-dns`, {
      method: 'POST',
    }),

  adminListMailboxes: (params?: {
    limit?: number;
    offset?: number;
    domain_id?: string;
    user_id?: string;
    status?: string;
    q?: string;
  }) =>
    apiRequest<Page<AdminMailbox>>(
      `/admin/mailserver/mailboxes${buildQuery({
        limit: params?.limit,
        offset: params?.offset,
        domain_id: params?.domain_id,
        user_id: params?.user_id,
        status: params?.status,
        q: params?.q,
      })}`,
    ),
  adminAssignMailbox: (payload: MailboxAssignInput, idempotencyKey?: string) =>
    apiRequest<OperationAccepted>('/admin/mailserver/mailboxes', {
      method: 'POST',
      headers: makeIdempotencyHeader(idempotencyKey),
      body: JSON.stringify(payload),
    }),
  adminPatchMailbox: (id: string, payload: MailboxPatchInput) =>
    apiRequest<OperationAccepted>(`/admin/mailserver/mailboxes/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  adminDeleteMailbox: (id: string) =>
    apiRequest<OperationAccepted>(`/admin/mailserver/mailboxes/${id}`, {
      method: 'DELETE',
    }),

  adminListOperations: (params?: { limit?: number; offset?: number; status?: string; kind?: string }) =>
    apiRequest<Page<MailServerOperation>>(
      `/admin/mailserver/cleanup-tasks${buildQuery({
        limit: params?.limit,
        offset: params?.offset,
        status: params?.status,
        kind: params?.kind,
      })}`,
    ),
  adminGetOperation: (id: string) =>
    apiRequest<MailServerOperation>(`/admin/mailserver/cleanup-tasks/${id}`),

  // --- User ---
  listClaimableDomains: () =>
    apiRequest<ClaimableDomainsResponse>('/mailserver/claimable-domains'),
  claimMailbox: (payload: MailboxClaimInput, idempotencyKey?: string) =>
    apiRequest<OperationAccepted>('/mailserver/claim', {
      method: 'POST',
      headers: makeIdempotencyHeader(idempotencyKey),
      body: JSON.stringify(payload),
    }),
  resetClientPassword: (mailboxId: string) =>
    apiRequest<ClientPasswordResponse>(`/mailserver/mailboxes/${mailboxId}/reset-client-password`, {
      method: 'POST',
    }),
  deleteMyMailbox: (mailboxId: string) =>
    apiRequest<OperationAccepted>(`/mailserver/mailboxes/${mailboxId}`, {
      method: 'DELETE',
    }),
  getUserOperation: (id: string) =>
    apiRequest<MailServerOperation>(`/mailserver/cleanup-tasks/${id}`),
};
