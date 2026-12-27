import { createContext, useContext } from 'react';
import { ApiError, apiRequest, getStepUpToken } from './client';
import { getActiveLocale, translateErrorCode } from '@/shared/i18n';
import { signalCurrentUserDetails } from '@/lib/webauthn/passkeys';
import type { APIToken, MailAccount, PiModelMatch, AIConfig, User } from './types';

// ============================================================
// Shared Admin Step-Up Context Bridge (avoids features/admin imports in components/)
// ============================================================

export interface StepUpContextValue {
  hasStepUpProvider: boolean;
  runWithStepUp: <T>(action: () => Promise<T>) => Promise<T | undefined>;
}

export const StepUpContext = createContext<StepUpContextValue>({
  hasStepUpProvider: false,
  runWithStepUp: async (action) => action(),
});

export function useStepUp(): StepUpContextValue {
  return useContext(StepUpContext);
}

// ============================================================
// Account Extended Profile & Backfill Types
// ============================================================

export interface MailAccountExtended extends MailAccount {
  signature_html?: string;
  signature_text?: string;
  send_as_aliases?: string[];
  undo_send_seconds?: number;
}

export type BackfillFolderRole = 'inbox' | 'sent' | 'archive' | 'spam' | 'trash' | 'drafts' | 'all';

export interface BackfillResult {
  fetched?: number;
  has_more?: boolean;
  folder_role?: string;
  oldest_uid?: number;
  queued: boolean;
}

export interface UpdateAccountProfileInput {
  signature_html?: string;
  signature_text?: string;
  send_as_aliases?: string[];
  undo_send_seconds?: number;
}

// ============================================================
// Privacy Filter Types (Outbound AI Redaction / Obfuscation)
// ============================================================

export type PrivacyMode = 'obfuscate' | 'placeholder';
export type PrivacyObservabilityRetention = 'surrogate' | 'redact' | 'original';
export type PrivacyArchiveRetention = 'surrogate' | 'original';
export type PrivacyEmbeddingMode = 'high_risk_only' | 'full' | 'off';

export interface PrivacyScopes {
  chat: boolean;
  classify: boolean;
  embedding_mode: PrivacyEmbeddingMode;
}

export interface PrivacyRule {
  id: string;
  name: string;
  kind: string;
  pattern: string;
  builtin: boolean;
  enabled: boolean;
  high_risk: boolean;
}

export interface PrivacyConfig {
  enabled: boolean;
  mode: PrivacyMode;
  apply_to_upstream: boolean;
  observability_retention: PrivacyObservabilityRetention;
  archive_retention: PrivacyArchiveRetention;
  scopes: PrivacyScopes;
  allowlist: string[];
  rules: PrivacyRule[];
  ner_endpoint: string;
}

export interface PrivacyScopesPatch {
  chat?: boolean;
  classify?: boolean;
  embedding_mode?: PrivacyEmbeddingMode;
}

export interface PrivacyConfigPatch {
  enabled?: boolean;
  mode?: PrivacyMode;
  apply_to_upstream?: boolean;
  observability_retention?: PrivacyObservabilityRetention;
  archive_retention?: PrivacyArchiveRetention;
  scopes?: PrivacyScopesPatch;
  allowlist?: string[];
  rules?: PrivacyRule[];
  ner_endpoint?: string;
}

export interface PrivacyHit {
  kind: string;
  rule_id: string;
  rule_name: string;
  start: number;
  end: number;
  original: string;
  surrogate: string;
  high_risk: boolean;
}

export interface PrivacyTryItResult {
  hits: PrivacyHit[];
  masked_text: string;
  restored_text: string;
  summary_by_kind: Record<string, number>;
}

export interface PrivacyRulesExport {
  version: number;
  exported_at: string;
  rules: PrivacyRule[];
  allowlist: string[];
}

export interface PrivacyRulesImportRequest {
  rules: PrivacyRule[];
  allowlist?: string[];
  mode?: 'merge' | 'replace';
}

export interface PrivacyDailyStat {
  date: string;
  kind: string;
  feature: string;
  hit_count: number;
  request_count: number;
}

export interface PrivacyStatsResponse {
  days: number;
  total_hits: number;
  by_kind: Record<string, number>;
  by_feature: Record<string, number>;
  daily: PrivacyDailyStat[];
}

// ============================================================
// AI Usage & Rate Limit Types
// ============================================================

export interface AIUsageBucket {
  key: string;
  calls: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  privacy_hits: number;
}

export interface AIUsageTotals {
  calls: number;
  error_calls?: number;
  error_rate?: number;
  avg_latency_ms?: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  privacy_hits: number;
}

export interface AIUsageLimits {
  daily_chat_limit: number;
  daily_classify_limit: number;
}

export interface AIUsageTopUser {
  user_id: string;
  user_email: string;
  display_name?: string;
  calls: number;
  error_calls?: number;
  error_rate?: number;
  avg_latency_ms?: number;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  privacy_hits: number;
}

export interface AIUsageSummary {
  error_calls?: number;
  error_rate?: number;
  avg_latency_ms?: number;
  totals?: AIUsageTotals;
  by_error_code?: Record<string, number>;
  top_users?: AIUsageTopUser[];
}

export interface AIUsageStatsResponse {
  days: number;
  totals: AIUsageTotals;
  by_day: AIUsageBucket[];
  by_feature: AIUsageBucket[];
  by_model: AIUsageBucket[];
  top_users?: AIUsageTopUser[];
  by_error_code?: Record<string, number>;
  summary?: AIUsageSummary;
  limits: AIUsageLimits;
}

// ============================================================
// Security, Governance, SMTP, Blocklist & Audit Log Types
// ============================================================

export interface AdminUserSummary {
  id: string;
  email: string;
  display_name: string;
  role: 'admin' | 'member' | string;
  totp_enabled: boolean;
  has_password?: boolean;
  is_active: boolean;
  email_verified_at?: string | null;
  last_active_at?: string;
  plan_id: string;
  total_credits: number;
  paid_credits: number;
  bonus_credits: number;
  mail_account_count: number;
  storage_used_bytes: number;
  tos_version?: string;
  tos_accepted_at?: string;
  created_at: string;
}

export interface AdminUsersListResponse {
  users: AdminUserSummary[];
  total: number;
  limit: number;
  offset: number;
}

export interface AdminUserSession {
  session_id_hash: string;
  user_id?: string;
  ip_address: string;
  last_used_ip: string;
  user_agent: string;
  login_method: string;
  created_at: string;
  last_active_at: string;
  expires_at: string;
  revoked_at?: string;
  revoke_reason?: string;
  is_current: boolean;
}

export interface AdminUserAPIToken extends APIToken {
  created_ip?: string;
  last_used_ip?: string;
  last_used_ua?: string;
}

export interface SystemSMTPConfig {
  host: string;
  port: number;
  username: string;
  has_password: boolean;
  from: string;
  security: 'starttls' | 'tls' | 'none' | string;
  source?: 'database' | 'env' | 'none' | string;
}

export interface SystemSMTPConfigInput {
  host: string;
  port: number;
  username: string;
  password?: string;
  clear_password?: boolean;
  from: string;
  security: string;
}

export interface SecurityAlertConfig {
  webhook_url: string;
  webhook_url_masked?: string;
  webhook_configured?: boolean;
  alert_email?: string;
  threshold_failed_logins_5m?: number;
  enabled: boolean;
}

export interface SecurityAlertConfigInput {
  enabled: boolean;
  webhook_url: string;
  clear_webhook_url?: boolean;
  alert_email?: string;
  threshold_failed_logins_5m?: number;
}

export interface AdminOIDCConfig {
  enabled: boolean;
  auto_register: boolean;
  provider_name: string;
  issuer_url: string;
  client_id: string;
  secret_set: boolean;
  source: 'database' | 'env' | 'none' | string;
  callback_url: string;
}

export interface AdminOIDCConfigInput {
  enabled: boolean;
  auto_register: boolean;
  provider_name: string;
  issuer_url: string;
  client_id: string;
  client_secret?: string;
  clear_secret?: boolean;
}

export interface AdminOIDCTestResult {
  ok: boolean;
  issuer: string;
  authorization_endpoint: string;
  token_endpoint: string;
}

export interface AdminMailOAuthConfig {
  google_client_id: string;
  google_secret_set: boolean;
  google_redirect_url: string;
  microsoft_client_id: string;
  microsoft_secret_set: boolean;
  microsoft_redirect_url: string;
  source: 'database' | 'env' | 'none' | string;
}

export interface AdminMailOAuthConfigInput {
  google_client_id: string;
  google_client_secret?: string;
  clear_google_secret?: boolean;
  microsoft_client_id: string;
  microsoft_client_secret?: string;
  clear_microsoft_secret?: boolean;
}

export interface AdminTurnstileConfig {
  site_key: string;
  secret_set: boolean;
  source: 'database' | 'env' | 'none' | string;
}

export interface AdminTurnstileConfigInput {
  site_key: string;
  secret_key?: string;
  clear_secret?: boolean;
}

export interface AdminObjectStorageConfig {
  backend: 'local' | 's3' | string;
  s3_endpoint: string;
  s3_bucket: string;
  s3_region: string;
  s3_access_key_id: string;
  s3_secret_set: boolean;
  s3_force_path_style: boolean;
  s3_presign_download: boolean;
  ondemand_threshold_bytes: number;
  source: 'database' | 'env' | string;
}

export interface AdminObjectStorageConfigInput {
  backend: 'local' | 's3';
  s3_endpoint: string;
  s3_bucket: string;
  s3_region: string;
  s3_access_key_id: string;
  s3_secret_access_key?: string;
  clear_secret?: boolean;
  s3_force_path_style: boolean;
  s3_presign_download: boolean;
  ondemand_threshold_bytes: number;
  force?: boolean;
}

export interface AdminObjectStorageTestInput {
  s3_endpoint?: string;
  s3_bucket?: string;
  s3_region?: string;
  s3_access_key_id?: string;
  s3_secret_access_key?: string;
  s3_force_path_style?: boolean;
}

export interface AdminObservabilityConfig {
  log_level: 'debug' | 'info' | 'warn' | 'error' | string;
  sentry_dsn_masked?: string;
  sentry_configured: boolean;
  metrics_token_set: boolean;
  idle_active_window_minutes: number;
  idle_offline_poll_interval_minutes: number;
  source: 'database' | 'env' | string;
}

export interface AdminObservabilityConfigInput {
  log_level: 'debug' | 'info' | 'warn' | 'error';
  sentry_dsn?: string;
  clear_sentry_dsn?: boolean;
  metrics_token?: string;
  rotate_metrics_token?: boolean;
  clear_metrics_token?: boolean;
  idle_active_window_minutes: number;
  idle_offline_poll_interval_minutes: number;
}

export interface SaveAdminObservabilityResponse {
  config: AdminObservabilityConfig;
  generated_metrics_token?: string;
}

export interface BlocklistEntry {
  id: string;
  block_type: 'ip' | 'email_domain';
  target: string;
  reason: string;
  expires_at?: string;
  created_by?: string;
  created_at: string;
}

export interface SecurityPosture24h {
  window_hours: number;
  generated_at: string;
  failed_logins_24h: number;
  ssrf_blocked_24h: number;
  idor_scan_suspected_24h: number;
  verification_lockouts_24h: number;
  active_admin_sessions: number;
  active_blocklist_rules: number;
}

export interface AuditLog {
  id: string;
  actor_user_id?: string | null;
  actor_email: string;
  action: string;
  target_type: string;
  target_id: string;
  ip_address: string;
  user_agent: string;
  status: 'success' | 'failure' | 'blocked' | string;
  request_id?: string;
  session_id_hash?: string;
  token_id?: string | null;
  metadata?: Record<string, unknown> | null;
  created_at: string;
}

export interface AuditLogsResponse {
  logs: AuditLog[];
  total: number;
  limit: number;
  offset: number;
}

export interface AuditLogQueryParams {
  action?: string;
  status?: string;
  actor_user_id?: string;
  ip_address?: string;
  q?: string;
  session_id_hash?: string;
  from?: string;
  to?: string;
  limit?: number;
  offset?: number;
}

// ============================================================
// Mail Rules & Trusted Senders Types
// ============================================================

export type RuleConditionField = 'from' | 'to' | 'subject' | 'body' | 'has_attachment' | 'folder_role';
export type RuleConditionOperator =
  | 'contains'
  | 'not_contains'
  | 'equals'
  | 'starts_with'
  | 'ends_with'
  | 'regex'
  | 'is_true'
  | 'is_false';
export type RuleActionType = 'archive' | 'mark_read' | 'add_label' | 'move_trash' | 'skip_ai';

export interface RuleCondition {
  field: RuleConditionField;
  operator: RuleConditionOperator;
  value: string;
}

export interface RuleAction {
  type: RuleActionType;
  value?: string;
}

export interface MailRule {
  id: string;
  user_id: string;
  name: string;
  priority: number;
  enabled: boolean;
  match_mode: 'all' | 'any';
  conditions: RuleCondition[];
  actions: RuleAction[];
  created_at: string;
  updated_at: string;
}

export interface MailRuleInput {
  name?: string;
  priority?: number;
  enabled?: boolean;
  match_mode?: 'all' | 'any';
  conditions?: RuleCondition[];
  actions?: RuleAction[];
}

export interface TrustedSender {
  id: string;
  sender_pattern: string;
  created_at: string;
}

// ============================================================
// Privacy Alias Provider Types (SimpleLogin / Addy.io)
// ============================================================

export type AliasProviderKind = 'simplelogin' | 'addy';

export interface PrivacyAliasProviderView {
  configured: boolean;
  provider?: AliasProviderKind | string;
  endpoint?: string;
  has_api_key: boolean;
  updated_at?: string;
}

export interface PrivacyAliasProviderInput {
  provider: AliasProviderKind;
  endpoint: string;
  api_key?: string;
}

export interface PrivacyAlias {
  id: string;
  email: string;
  enabled: boolean;
  note: string;
  created_at?: string;
  forward_count: number;
  block_count: number;
}

export interface CreatePrivacyAliasInput {
  note?: string;
  description?: string;
  prefix?: string;
  domain?: string;
}

export interface UpdatePrivacyAliasInput {
  enabled?: boolean;
  note?: string;
}

// ============================================================
// System Health Dashboard Types
// ============================================================

export interface RuntimeStatus {
  go_version: string;
  started_at: string;
  uptime_seconds: number;
  goroutines: number;
  num_cpu: number;
  alloc_bytes: number;
  heap_alloc_bytes: number;
  heap_inuse_bytes: number;
  heap_idle_bytes: number;
  heap_objects: number;
  sys_bytes: number;
  gc_cycles: number;
  gc_pause_total_ms: number;
}

export interface TableSize {
  name: string;
  total_bytes: number;
  table_bytes: number;
  index_bytes: number;
  estimated_rows: number;
}

export interface DatabaseStatus {
  healthy: boolean;
  error?: string;
  total_size_bytes: number;
  pool_total_conns: number;
  pool_acquired_conns: number;
  pool_idle_conns: number;
  pool_max_conns: number;
  active_connections: number;
  connections_by_state: Record<string, number>;
  tables: TableSize[];
}

export interface ValkeyStatus {
  healthy: boolean;
  error?: string;
  used_memory_bytes: number;
  used_memory_rss_bytes: number;
  used_memory_peak_bytes: number;
  maxmemory_bytes: number;
  memory_usage_ratio: number;
  maxmemory_policy: string;
  connected_clients: number;
  db_keys: number;
  aof_enabled: boolean;
  uptime_seconds: number;
}

export interface QueueStats {
  name: string;
  pending: number;
  active: number;
  scheduled: number;
  retry: number;
  archived: number;
  completed: number;
  aggregating: number;
  processed_today: number;
  failed_today: number;
  processed_total: number;
  failed_total: number;
  memory_usage_bytes: number;
  latency_seconds: number;
  paused: boolean;
}

export interface FailedTaskSummary {
  id: string;
  queue: string;
  type: string;
  state: string;
  retried: number;
  max_retry: number;
  last_err: string;
  last_failed_at?: string;
  next_process_at?: string;
}

export interface QueuesStatus {
  healthy: boolean;
  error?: string;
  queues: QueueStats[];
  recent_failed_tasks: FailedTaskSummary[];
}

export interface AccountSyncError {
  account_id: string;
  email: string;
  provider_preset: string;
  sync_status: string;
  last_error: string;
  last_sync_at?: string;
  updated_at: string;
}

export interface IMAPIdleStatus {
  worker_running: boolean;
  online_connections: number;
  total_accounts: number;
  active_accounts: number;
  accounts_by_status: Record<string, number>;
  recent_sync_errors: AccountSyncError[];
}

export interface BlobDiskStatus {
  backend?: string;
  dir: string;
  total_bytes: number;
  file_count: number;
  fs_total_bytes: number;
  fs_available_bytes: number;
  fs_used_ratio: number;
  scanned_at: string;
  error?: string;
}

export interface SystemStatus {
  status: 'healthy' | 'degraded' | string;
  collected_at: string;
  runtime: RuntimeStatus;
  database: DatabaseStatus;
  valkey: ValkeyStatus;
  queues: QueuesStatus;
  imap_idle: IMAPIdleStatus;
  blob_storage: BlobDiskStatus;
  warnings: string[];
}

// ============================================================
// API Functions — Privacy Filter
// ============================================================

export function getPrivacyConfig(): Promise<{ config: PrivacyConfig }> {
  return apiRequest<{ config: PrivacyConfig }>('/admin/privacy/config');
}

export function updatePrivacyConfig(patch: PrivacyConfigPatch): Promise<{ config: PrivacyConfig }> {
  return apiRequest<{ config: PrivacyConfig }>('/admin/privacy/config', {
    method: 'PATCH',
    body: JSON.stringify(patch),
  });
}

export function testPrivacyFilter(payload: {
  text: string;
  config?: PrivacyConfig;
  high_risk_only?: boolean;
}): Promise<PrivacyTryItResult> {
  return apiRequest<PrivacyTryItResult>('/admin/privacy/test', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function exportPrivacyRules(customOnly = false): Promise<PrivacyRulesExport> {
  const qs = customOnly ? '?custom_only=true' : '';
  return apiRequest<PrivacyRulesExport>(`/admin/privacy/rules/export${qs}`);
}

export function importPrivacyRules(
  payload: PrivacyRulesImportRequest,
): Promise<{ imported: number; config: PrivacyConfig }> {
  return apiRequest<{ imported: number; config: PrivacyConfig }>('/admin/privacy/rules/import', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function getPrivacyStats(days = 30): Promise<PrivacyStatsResponse> {
  return apiRequest<PrivacyStatsResponse>(`/admin/privacy/stats?days=${encodeURIComponent(String(days))}`);
}

// ============================================================
// API Functions — AI Usage & Daily Limits
// ============================================================

export function getAIUsage(days = 30): Promise<AIUsageStatsResponse> {
  return apiRequest<AIUsageStatsResponse>(`/admin/ai/usage?days=${encodeURIComponent(String(days))}`);
}

export function updateAILimits(payload: {
  daily_chat_limit?: number;
  daily_classify_limit?: number;
}): Promise<AIUsageLimits> {
  return apiRequest<AIUsageLimits>('/admin/ai/limits', {
    method: 'PATCH',
    body: JSON.stringify(payload),
  });
}

export interface AdminAIConfigPatchPayload {
  base_url?: string;
  api_key?: string;
  clear_api_key?: boolean;
  chat_model?: string;
  classify_model?: string;
  user_agent?: string;
  embedding_base_url?: string;
  embedding_api_key?: string;
  clear_embedding_api_key?: boolean;
  embedding_model?: string;
  embedding_user_agent?: string;
  jev_enabled?: boolean;
  jev_base_url?: string;
  jev_api_key?: string;
  clear_jev_api_key?: boolean;
  jev_model?: string;
  reset_to_defaults?: boolean;
}

export function patchAdminAIConfig(payload: AdminAIConfigPatchPayload): Promise<{
  config: AIConfig;
  chat_model_meta?: PiModelMatch;
  classify_model_meta?: PiModelMatch;
  classify_queued?: number;
}> {
  return apiRequest('/admin/ai/config', {
    method: 'PATCH',
    body: JSON.stringify(payload),
  });
}

// ============================================================
// API Functions — Security, User Governance & Audit Logs
// ============================================================

export function listAdminUsers(params?: {
  q?: string;
  role?: string;
  is_active?: boolean;
  limit?: number;
  offset?: number;
}): Promise<AdminUsersListResponse> {
  const sp = new URLSearchParams();
  if (params?.q?.trim()) sp.set('q', params.q.trim());
  if (params?.role?.trim()) sp.set('role', params.role.trim());
  if (params?.is_active !== undefined) sp.set('is_active', String(params.is_active));
  if (params?.limit !== undefined) sp.set('limit', String(params.limit));
  if (params?.offset !== undefined) sp.set('offset', String(params.offset));
  const qs = sp.toString();
  return apiRequest<Partial<AdminUsersListResponse> & { users: AdminUserSummary[] }>(
    `/admin/users${qs ? `?${qs}` : ''}`,
  ).then((res) => ({
    users: res.users ?? [],
    total: res.total ?? (res.users?.length ?? 0),
    limit: res.limit ?? params?.limit ?? 50,
    offset: res.offset ?? params?.offset ?? 0,
  }));
}

export function disableAdminUserTOTP(userId: string): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(`/admin/users/${encodeURIComponent(userId)}/disable-totp`, {
    method: 'POST',
  });
}

export function setAdminUserRole(
  userId: string,
  role: 'admin' | 'member' | 'user',
): Promise<{ user: User }> {
  return apiRequest<{ user: User }>(`/admin/users/${encodeURIComponent(userId)}/role`, {
    method: 'PATCH',
    body: JSON.stringify({ role }),
  });
}

export function listAdminUserSessions(userId: string): Promise<{ sessions: AdminUserSession[] }> {
  return apiRequest<{ sessions: AdminUserSession[] }>(
    `/admin/users/${encodeURIComponent(userId)}/sessions`,
  );
}

export function listAdminUserMcpTokens(userId: string): Promise<{ tokens: AdminUserAPIToken[] }> {
  return apiRequest<{ tokens: AdminUserAPIToken[] }>(
    `/admin/users/${encodeURIComponent(userId)}/mcp-tokens`,
  );
}

export function revokeAdminUserMcpToken(
  userId: string,
  tokenId: string,
): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(
    `/admin/users/${encodeURIComponent(userId)}/mcp-tokens/${encodeURIComponent(tokenId)}`,
    { method: 'DELETE' },
  );
}

export function getAdminSMTPConfig(): Promise<{ config: SystemSMTPConfig }> {
  return apiRequest<{ config: SystemSMTPConfig }>('/admin/smtp/config');
}

export function saveAdminSMTPConfig(
  payload: SystemSMTPConfigInput,
): Promise<{ config: SystemSMTPConfig }> {
  return apiRequest<{ config: SystemSMTPConfig }>('/admin/smtp/config', {
    method: 'PUT',
    body: JSON.stringify(payload),
  });
}

export function testAdminSMTPConfig(toEmail?: string): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>('/admin/smtp/test', {
    method: 'POST',
    body: JSON.stringify(toEmail?.trim() ? { to_email: toEmail.trim() } : {}),
  });
}

export function getAdminSecurityAlerts(): Promise<{ config: SecurityAlertConfig }> {
  return apiRequest<{ config: SecurityAlertConfig }>('/admin/security/alerts');
}

export function saveAdminSecurityAlerts(
  payload: SecurityAlertConfigInput,
): Promise<{ config: SecurityAlertConfig }> {
  return apiRequest<{ config: SecurityAlertConfig }>('/admin/security/alerts', {
    method: 'PUT',
    body: JSON.stringify(payload),
  });
}

export function getAdminOIDCConfig(): Promise<{ config: AdminOIDCConfig }> {
  return apiRequest<{ config: AdminOIDCConfig }>('/admin/security/oidc');
}

export function saveAdminOIDCConfig(
  payload: AdminOIDCConfigInput,
): Promise<{ config: AdminOIDCConfig }> {
  return apiRequest<{ config: AdminOIDCConfig }>('/admin/security/oidc', {
    method: 'PUT',
    body: JSON.stringify(payload),
  });
}

export function testAdminOIDCConfig(issuerUrl?: string): Promise<AdminOIDCTestResult> {
  return apiRequest<AdminOIDCTestResult>('/admin/security/oidc/test', {
    method: 'POST',
    body: JSON.stringify(issuerUrl?.trim() ? { issuer_url: issuerUrl.trim() } : {}),
  });
}

export function getAdminMailOAuthConfig(): Promise<{ config: AdminMailOAuthConfig }> {
  return apiRequest<{ config: AdminMailOAuthConfig }>('/admin/security/oauth');
}

export function saveAdminMailOAuthConfig(
  payload: AdminMailOAuthConfigInput,
): Promise<{ config: AdminMailOAuthConfig }> {
  return apiRequest<{ config: AdminMailOAuthConfig }>('/admin/security/oauth', {
    method: 'PUT',
    body: JSON.stringify(payload),
  });
}

export function getAdminTurnstileConfig(): Promise<{ config: AdminTurnstileConfig }> {
  return apiRequest<{ config: AdminTurnstileConfig }>('/admin/security/turnstile');
}

export function saveAdminTurnstileConfig(
  payload: AdminTurnstileConfigInput,
): Promise<{ config: AdminTurnstileConfig }> {
  return apiRequest<{ config: AdminTurnstileConfig }>('/admin/security/turnstile', {
    method: 'PUT',
    body: JSON.stringify(payload),
  });
}

export function getAdminObjectStorageConfig(): Promise<{ config: AdminObjectStorageConfig }> {
  return apiRequest<{ config: AdminObjectStorageConfig }>('/admin/infra/storage-config');
}

export function saveAdminObjectStorageConfig(
  payload: AdminObjectStorageConfigInput,
): Promise<{ config: AdminObjectStorageConfig }> {
  return apiRequest<{ config: AdminObjectStorageConfig }>('/admin/infra/storage-config', {
    method: 'PUT',
    body: JSON.stringify(payload),
  });
}

export function testAdminObjectStorageConfig(
  payload: AdminObjectStorageTestInput,
): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>('/admin/infra/storage-config/test', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function getAdminObservabilityConfig(): Promise<{ config: AdminObservabilityConfig }> {
  return apiRequest<{ config: AdminObservabilityConfig }>('/admin/infra/observability');
}

export function saveAdminObservabilityConfig(
  payload: AdminObservabilityConfigInput,
): Promise<SaveAdminObservabilityResponse> {
  return apiRequest<SaveAdminObservabilityResponse>('/admin/infra/observability', {
    method: 'PUT',
    body: JSON.stringify(payload),
  });
}

export function listAdminBlocklist(type?: string): Promise<{ entries: BlocklistEntry[] }> {
  const qs = type?.trim() ? `?type=${encodeURIComponent(type.trim())}` : '';
  return apiRequest<{ entries: BlocklistEntry[] }>(`/admin/security/blocklist${qs}`);
}

export function addAdminBlocklistEntry(payload: {
  block_type: 'ip' | 'email_domain';
  target: string;
  reason?: string;
  expires_in_hours?: number;
}): Promise<{ entry: BlocklistEntry }> {
  return apiRequest<{ entry: BlocklistEntry }>('/admin/security/blocklist', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function removeAdminBlocklistEntry(id: string): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(`/admin/security/blocklist/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

export function getAdminSecurityPosture(): Promise<{ posture: SecurityPosture24h }> {
  return apiRequest<{ posture: SecurityPosture24h }>('/admin/security/posture');
}

export async function updateOwnProfile(payload: {
  display_name: string;
}): Promise<{ user: User; rp_id?: string; passkey_user_id?: string }> {
  const res = await apiRequest<{ user: User; rp_id?: string; passkey_user_id?: string }>('/auth/profile', {
    method: 'PATCH',
    body: JSON.stringify(payload),
  });
  if (res.rp_id && res.passkey_user_id && res.user?.email) {
    void signalCurrentUserDetails(res.rp_id, res.passkey_user_id, res.user.email, res.user.display_name);
  }
  return res;
}

export function changeOwnPassword(payload: {
  current_password: string;
  new_password: string;
}): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>('/auth/password', {
    method: 'PATCH',
    body: JSON.stringify(payload),
  });
}

export function enableTOTPWithRecovery(code: string): Promise<{ ok: boolean; recovery_codes?: string[] }> {
  return apiRequest<{ ok: boolean; recovery_codes?: string[] }>('/auth/totp/enable', {
    method: 'POST',
    body: JSON.stringify({ code }),
  });
}

export function regenerateTOTPRecoveryCodes(
  password = '',
  totp_code?: string,
): Promise<{ recovery_codes: string[] }> {
  const stepUp = getStepUpToken();
  const payload: { password: string; totp_code?: string } = { password };
  if (totp_code !== undefined && totp_code !== '') {
    payload.totp_code = totp_code;
  }
  return apiRequest<{ recovery_codes: string[] }>('/auth/totp/recovery-codes', {
    method: 'POST',
    headers: stepUp ? { 'X-Bryfo-Step-Up': stepUp } : undefined,
    body: JSON.stringify(payload),
  });
}

export function createAdminUser(payload: {
  email: string;
  display_name: string;
  password: string;
  role: 'admin' | 'member' | string;
  email_verified: boolean;
}): Promise<{ user: User }> {
  return apiRequest<{ user: User }>('/admin/users', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}

export function deleteAdminUser(userId: string): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(`/admin/users/${encodeURIComponent(userId)}`, {
    method: 'DELETE',
  });
}

export function verifyAdminUserEmail(
  userId: string,
  verified: boolean,
): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(`/admin/users/${encodeURIComponent(userId)}/verify-email`, {
    method: 'POST',
    body: JSON.stringify({ verified }),
  });
}

export function revokeAdminUserSessionByHash(
  userId: string,
  hash: string,
): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(
    `/admin/users/${encodeURIComponent(userId)}/sessions/${encodeURIComponent(hash)}`,
    { method: 'DELETE' },
  );
}

export function listAdminUserMailAccounts(
  userId: string,
): Promise<{ accounts: MailAccount[] }> {
  return apiRequest<{ accounts?: MailAccount[] } | MailAccount[]>(
    `/admin/users/${encodeURIComponent(userId)}/mail-accounts`,
  ).then((res) => ({
    accounts: Array.isArray(res) ? res : (res.accounts ?? []),
  }));
}

export function syncAdminUserMailAccount(
  userId: string,
  accId: string,
): Promise<{ ok?: boolean; queued?: boolean }> {
  return apiRequest<{ ok?: boolean; queued?: boolean }>(
    `/admin/users/${encodeURIComponent(userId)}/mail-accounts/${encodeURIComponent(accId)}/sync`,
    { method: 'POST' },
  );
}

export function setAdminUserStatus(userId: string, isActive: boolean): Promise<{ user: User }> {
  return apiRequest<{ user: User }>(`/admin/users/${encodeURIComponent(userId)}/status`, {
    method: 'POST',
    body: JSON.stringify({ is_active: isActive }),
  });
}

export function resetAdminUserPassword(userId: string, newPassword: string): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(`/admin/users/${encodeURIComponent(userId)}/reset-password`, {
    method: 'POST',
    body: JSON.stringify({ new_password: newPassword }),
  });
}

export function revokeAdminUserSessions(userId: string): Promise<{ ok: boolean; revoked_count: number }> {
  return apiRequest<{ ok: boolean; revoked_count: number }>(
    `/admin/users/${encodeURIComponent(userId)}/revoke-sessions`,
    { method: 'POST' },
  );
}

function buildAuditLogsSearchParams(params?: AuditLogQueryParams): URLSearchParams {
  const sp = new URLSearchParams();
  if (params?.action) sp.set('action', params.action);
  if (params?.status) sp.set('status', params.status);
  if (params?.actor_user_id) sp.set('actor_user_id', params.actor_user_id);
  if (params?.ip_address?.trim()) sp.set('ip_address', params.ip_address.trim());
  if (params?.q?.trim()) sp.set('q', params.q.trim());
  if (params?.session_id_hash?.trim()) sp.set('session_id_hash', params.session_id_hash.trim());
  if (params?.from?.trim()) sp.set('from', params.from.trim());
  if (params?.to?.trim()) sp.set('to', params.to.trim());
  if (params?.limit !== undefined) sp.set('limit', String(params.limit));
  if (params?.offset !== undefined) sp.set('offset', String(params.offset));
  return sp;
}

export function listAuditLogs(params?: AuditLogQueryParams): Promise<AuditLogsResponse> {
  const qs = buildAuditLogsSearchParams(params).toString();
  return apiRequest<AuditLogsResponse>(`/admin/audit-logs${qs ? `?${qs}` : ''}`);
}

export function listAuditActions(): Promise<{ actions: string[] }> {
  return apiRequest<{ actions: string[] }>('/admin/audit-logs/actions');
}

export function buildAuditLogsExportUrl(params?: AuditLogQueryParams): string {
  const qs = buildAuditLogsSearchParams(params).toString();
  return `/api/v1/admin/audit-logs/export${qs ? `?${qs}` : ''}`;
}

export async function exportAuditLogsJSONL(
  params?: AuditLogQueryParams,
): Promise<{ filename: string; sha256?: string; count?: number }> {
  const url = buildAuditLogsExportUrl(params);
  const headers: Record<string, string> = {
    'Accept-Language': getActiveLocale(),
  };
  const stepUp = getStepUpToken();
  if (stepUp) {
    headers['X-Bryfo-Step-Up'] = stepUp;
  }
  const res = await fetch(url, {
    method: 'GET',
    credentials: 'include',
    headers,
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    let code = '';
    let details: Record<string, unknown> | undefined;
    try {
      const body = (await res.json()) as {
        code?: string;
        error?: string;
        details?: Record<string, unknown>;
      };
      if (body.code) code = body.code;
      if (body.error) msg = body.error;
      if (body.details) details = body.details;
    } catch {
      // ignore non-json error body
    }
    throw new ApiError(res.status, code ? translateErrorCode(code, msg) : msg, code, details);
  }
  const bytes = new Uint8Array(await res.arrayBuffer());
  let sha256 = res.headers.get('X-Audit-Export-SHA256')?.trim() || undefined;
  const rawCount = res.headers.get('X-Audit-Export-Count')?.trim();
  const parsedCount = rawCount != null && rawCount !== '' ? Number.parseInt(rawCount, 10) : Number.NaN;
  let count = Number.isFinite(parsedCount) ? parsedCount : undefined;

  if (!sha256 && typeof globalThis.crypto?.subtle?.digest === 'function') {
    try {
      const digest = await globalThis.crypto.subtle.digest('SHA-256', bytes);
      sha256 = Array.from(new Uint8Array(digest))
        .map((b) => b.toString(16).padStart(2, '0'))
        .join('');
    } catch {
      // Ignore WebCrypto errors in non-secure test contexts
    }
  }
  if (count === undefined) {
    try {
      const text = new TextDecoder().decode(bytes);
      count = text ? text.split('\n').filter((line) => line.trim().length > 0).length : 0;
    } catch {
      // Leave count undefined if decoding fails
    }
  }

  const cd = res.headers.get('Content-Disposition') ?? '';
  const rfc5987Match = cd.match(/filename\*\s*=\s*(?:UTF-8|utf-8)''([^;\r\n]+)/);
  let filename = '';
  if (rfc5987Match?.[1]) {
    try {
      filename = decodeURIComponent(rfc5987Match[1].trim());
    } catch {
      filename = rfc5987Match[1].trim();
    }
  }
  if (!filename) {
    const match = cd.match(/filename="?([^";\r\n]+)"?/i);
    filename = match?.[1]?.trim() || `bryfo-audit-logs-${Date.now()}.jsonl`;
  }

  const blob = new Blob([bytes], { type: 'application/x-ndjson;charset=utf-8' });
  const blobUrl = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = blobUrl;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  window.setTimeout(() => URL.revokeObjectURL(blobUrl), 1000);
  return { filename, sha256, count };
}

// ============================================================
// API Functions — Mail Rules & Trusted Senders
// ============================================================

export function listMailRules(): Promise<{ rules: MailRule[] }> {
  return apiRequest<{ rules: MailRule[] }>('/rules');
}

export function createMailRule(
  input: Required<Pick<MailRuleInput, 'name' | 'match_mode' | 'conditions' | 'actions'>> &
    Pick<MailRuleInput, 'priority' | 'enabled'>,
): Promise<{ rule: MailRule }> {
  return apiRequest<{ rule: MailRule }>('/rules', {
    method: 'POST',
    body: JSON.stringify(input),
  });
}

export function updateMailRule(id: string, input: MailRuleInput): Promise<{ rule: MailRule }> {
  return apiRequest<{ rule: MailRule }>(`/rules/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(input),
  });
}

export function deleteMailRule(id: string): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(`/rules/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

export function listTrustedSenders(): Promise<{ trusted_senders: TrustedSender[] }> {
  return apiRequest<{ trusted_senders: TrustedSender[] }>('/privacy/trusted-senders');
}

export function addTrustedSender(senderPattern: string): Promise<{ trusted_sender: TrustedSender }> {
  return apiRequest<{ trusted_sender: TrustedSender }>('/privacy/trusted-senders', {
    method: 'POST',
    body: JSON.stringify({ sender_pattern: senderPattern }),
  });
}

export function deleteTrustedSender(id: string): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>(`/privacy/trusted-senders/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
}

// ============================================================
// API Functions — Account Profile, Backfill & Privacy Aliases
// ============================================================

export function backfillAccountWithRole(
  accountId: string,
  folderRole: BackfillFolderRole,
  asyncMode = false,
): Promise<BackfillResult> {
  return apiRequest<BackfillResult>(`/accounts/${encodeURIComponent(accountId)}/backfill`, {
    method: 'POST',
    body: JSON.stringify({ folder_role: folderRole, async: asyncMode }),
  });
}

export function updateAccountProfile(
  accountId: string,
  input: UpdateAccountProfileInput,
): Promise<{ account: MailAccountExtended }> {
  return apiRequest<{ account: MailAccountExtended }>(`/accounts/${encodeURIComponent(accountId)}/profile`, {
    method: 'PATCH',
    body: JSON.stringify(input),
  });
}

export function getAliasProvider(): Promise<PrivacyAliasProviderView> {
  return apiRequest<PrivacyAliasProviderView>('/aliases/provider');
}

export function saveAliasProvider(input: PrivacyAliasProviderInput): Promise<PrivacyAliasProviderView> {
  return apiRequest<PrivacyAliasProviderView>('/aliases/provider', {
    method: 'PUT',
    body: JSON.stringify(input),
  });
}

export function listPrivacyAliases(): Promise<{ aliases: PrivacyAlias[] }> {
  return apiRequest<{ aliases: PrivacyAlias[] }>('/aliases');
}

export function createPrivacyAlias(input?: CreatePrivacyAliasInput): Promise<{ alias: PrivacyAlias }> {
  return apiRequest<{ alias: PrivacyAlias }>('/aliases', {
    method: 'POST',
    body: JSON.stringify(input ?? {}),
  });
}

export function togglePrivacyAlias(
  aliasId: string,
  enabled: boolean,
  note?: string,
): Promise<{ alias: PrivacyAlias }> {
  const payload: UpdatePrivacyAliasInput = { enabled };
  if (note !== undefined) payload.note = note;
  return apiRequest<{ alias: PrivacyAlias }>(`/aliases/${encodeURIComponent(aliasId)}`, {
    method: 'PATCH',
    body: JSON.stringify(payload),
  });
}

// ============================================================
// API Functions — System Health Dashboard
// ============================================================

export function getSystemStatus(): Promise<SystemStatus> {
  return apiRequest<SystemStatus>('/admin/system/status');
}

export function retryArchivedQueueTasks(queue?: string): Promise<{ ok: boolean; retried_count: number }> {
  return apiRequest<{ ok: boolean; retried_count: number }>('/admin/system/queues/archived/retry', {
    method: 'POST',
    body: JSON.stringify(queue ? { queue } : {}),
  });
}

export function clearArchivedQueueTasks(queue?: string): Promise<{ ok: boolean; deleted_count: number }> {
  return apiRequest<{ ok: boolean; deleted_count: number }>('/admin/system/queues/archived/clear', {
    method: 'POST',
    body: JSON.stringify(queue ? { queue } : {}),
  });
}

export function actOnQueueTask(payload: {
  queue: string;
  id: string;
  action: 'retry' | 'delete';
}): Promise<{ ok: boolean }> {
  return apiRequest<{ ok: boolean }>('/admin/system/queues/tasks/action', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
}
