import type { ManagedMailbox } from '@/shared/api/mailserver';

export interface User {
  id: string;
  email: string;
  display_name: string;
  role: 'admin' | 'member';
  is_active: boolean;
  totp_enabled: boolean;
  screener_enabled?: boolean;
  has_password?: boolean;
  has_oidc?: boolean;
  has_passkeys?: boolean;
  email_verified_at?: string | null;
  created_at: string;
}

export interface DesktopCapabilities {
  oauth_exchange?: boolean;
  mail_oauth_desktop?: boolean;
  local_bootstrap?: boolean;
}

export interface AuthProvidersInfo {
  password_enabled?: boolean;
  passkeys_enabled?: boolean;
  oidc_enabled: boolean;
  oidc_provider_name: string;
  site_name?: string;
  server_version?: string;
  desktop_capabilities?: DesktopCapabilities;
  deployment_mode?: 'self_hosted' | 'cloud' | 'local';
  billing_enabled?: boolean;
  open_registration?: boolean;
  require_email_verify?: boolean;
  turnstile_site_key?: string;
  system_smtp_configured?: boolean;
  emergency_read_only?: boolean;
  outbound_smtp_paused?: boolean;
  mcp_disabled?: boolean;
  ai_disabled?: boolean;
  invite_and_oidc_register_paused?: boolean;
  maintenance_banner?: string;
}

export interface UserSession {
  session_id_hash: string;
  user_id: string;
  ip_address: string;
  last_used_ip: string;
  user_agent: string;
  login_method: string;
  created_at: string;
  last_active_at: string;
  expires_at: string;
  is_current: boolean;
}

export interface TOTPSetupResponse {
  secret: string;
  otpauth_url: string;
}

export interface Invite {
  id: string;
  code_hint: string;
  max_uses: number;
  used_count: number;
  expires_at?: string;
  revoked_at?: string;
  created_at: string;
}

export interface ProviderPreset {
  id: string;
  name: string;
  imap_host: string;
  imap_port: number;
  imap_security: 'tls' | 'starttls';
  smtp_host: string;
  smtp_port: number;
  smtp_security: 'tls' | 'starttls';
  server_saves_sent: boolean;
  default_color: string;
  hint: string;
}

export interface MailOAuthProviderInfo {
  id: string;
  name: string;
  enabled: boolean;
}

export interface MailAccount {
  id: string;
  user_id: string;
  email: string;
  display_name: string;
  provider_preset: string;
  auth_type: string;
  imap_host: string;
  imap_port: number;
  imap_security: 'tls' | 'starttls';
  smtp_host: string;
  smtp_port: number;
  smtp_security: 'tls' | 'starttls';
  username: string;
  server_saves_sent: boolean;
  color_hex: string;
  sync_status: 'idle' | 'syncing' | 'error' | 'auth_required' | 'paused';
  last_error?: string;
  last_sync_at?: string;
  signature_html?: string;
  signature_text?: string;
  send_as_aliases?: string[];
  undo_send_seconds?: number;
  is_managed?: boolean;
  managed_mailbox?: ManagedMailbox | null;
  created_at: string;
}

export interface Address {
  name: string;
  email: string;
}

export interface Label {
  id: string;
  name: string;
  color_hex: string;
  imap_keyword?: string;
}

export type AICategory = 'all' | 'primary' | 'updates' | 'newsletters' | 'promotions' | 'social';

export interface ThreadSummary {
  otp_code?: string;
  id: string;
  account_id: string;
  account_email: string;
  account_name: string;
  account_color: string;
  subject: string;
  snippet: string;
  participants: Address[];
  primary_sender: string;
  message_count: number;
  unread_count: number;
  is_starred: boolean;
  has_attachments: boolean;
  primary_role: string;
  ai_category?: string;
  snoozed_until?: string;
  followup_at?: string | null;
  followup_triggered?: boolean;
  screener_status?: 'approved' | 'pending' | 'blocked';
  labels?: Label[];
  last_message_at: string;
}

export interface AttachmentMeta {
  id: string;
  message_id: string;
  filename: string;
  content_type: string;
  size_bytes: number;
  content_id?: string;
  is_inline: boolean;
  stored_remotely?: boolean;
}

export interface UploadedBlob {
  id: string;
  filename: string;
  content_type: string;
  size_bytes: number;
}

export interface MessageAuthResults {
  spf?: string;
  dkim?: string;
  dmarc?: string;
  raw?: string;
}

export interface CalendarAttendee {
  name?: string;
  email: string;
  status?: string;
  role?: string;
}

export interface CalendarEventMeta {
  uid: string;
  method?: string;
  summary: string;
  description?: string;
  location?: string;
  start_at?: string;
  end_at?: string;
  all_day?: boolean;
  organizer?: string;
  organizer_cn?: string;
  attendees?: CalendarAttendee[];
  status?: string;
  sequence?: number;
  raw_ics?: string;
}

export interface CustomFolder {
  id: string;
  account_id: string;
  remote_path: string;
  display_name: string;
  role: string;
  unread_count: number;
  total_count: number;
  synced_at?: string;
}

export interface Contact {
  id: string;
  email: string;
  display_name: string;
  interaction_count: number;
  last_contacted_at: string;
  notes: string;
  created_at: string;
  updated_at: string;
}

export interface PushPreferences {
  enabled: boolean;
  primary_only: boolean;
  hide_preview: boolean;
  quiet_hours_start: string;
  quiet_hours_end: string;
  timezone?: string;
  locale?: string;
  disabled_account_ids: string[];
  updated_at?: string;
}

export interface AccountImportResult {
  imported: number;
  skipped: number;
  failed: number;
}

export type MigrationExportScope = 'config_only' | 'full';

export interface MigrationRestoreSummary {
  scope: string;
  accounts_created: number;
  accounts_updated: number;
  accounts_credentials_restored: number;
  auth_required_accounts: string[];
  labels_restored: number;
  rules_restored: number;
  templates_restored: number;
  contacts_restored: number;
  trusted_senders_restored: number;
  screener_senders_restored: number;
  unsubscribed_restored: number;
  notes_restored: number;
  privacy_restored: boolean;
  ai_config_restored: boolean;
  ai_key_restored: boolean;
  alias_key_restored: boolean;
  has_credentials_vault: boolean;
  credentials_unlocked: boolean;
  messages_imported: number;
  messages_skipped: number;
  messages_failed: number;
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

export interface MessageDetail {
  id: string;
  account_id: string;
  thread_id: string;
  folder_id: string;
  rfc_message_id: string;
  in_reply_to: string;
  references: string[];
  from_name: string;
  from_email: string;
  from_alias?: string;
  to: Address[];
  cc: Address[];
  reply_to?: Address[];
  subject: string;
  body_text: string;
  body_html: string;
  is_read: boolean;
  is_starred: boolean;
  is_draft?: boolean;
  is_ai_predraft?: boolean;
  send_status?: string;
  send_error?: string | null;
  sent_at: string;
  list_unsubscribe_url?: string;
  list_unsubscribe_post?: boolean;
  auth_results?: MessageAuthResults;
  calendar_event?: CalendarEventMeta;
  attachments: AttachmentMeta[];
}

export type Message = MessageDetail;

export interface TrustedSender {
  id: string;
  sender_pattern: string;
  created_at: string;
}

export interface UnsubscribeResult {
  method: 'one_click_post' | 'mailto' | 'url' | string;
  executed: boolean;
  url?: string;
  mailto?: string;
  status_code?: number;
  message: string;
}

export interface SendEmailResponse {
  ok?: boolean;
  scheduled?: boolean;
  status?: 'sent' | 'queued' | string;
  rfc_message_id?: string;
  undo_token?: string;
  undo_expires_at?: string;
  draft_id?: string;
}

export interface BackfillResponse {
  queued: boolean;
  fetched?: number;
  has_more?: boolean;
  folder_role?: string;
  oldest_uid?: number;
}

export interface PrivacyAliasProviderView {
  configured: boolean;
  provider?: string;
  endpoint?: string;
  has_api_key: boolean;
  updated_at?: string;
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

export interface ThreadDetail {
  thread: ThreadSummary;
  messages: MessageDetail[];
  drafts?: Draft[];
}

export interface UnreadSummary {
  total_inbox: number;
  by_account: Record<string, number>;
  by_role: Record<string, number>;
  total_by_role?: Record<string, number>;
  awaiting_count?: number;
  followup_due_count?: number;
  screener_count?: number;
}

export interface Draft {
  id: string;
  account_id: string;
  from_alias?: string;
  thread_id: string;
  to: Address[];
  cc: Address[];
  bcc: Address[];
  subject: string;
  body_html: string;
  body_text: string;
  in_reply_to?: string;
  references?: string[];
  attachment_ids: string[];
  attachments?: AttachmentMeta[];
  send_status?: string;
  send_error?: string | null;
  scheduled_send_at?: string;
  is_ai_predraft?: boolean;
  updated_at: string;
}

export interface ScheduledMessage {
  id: string;
  account_id: string;
  account_email: string;
  to: Address[];
  subject: string;
  snippet: string;
  send_status: string;
  scheduled_send_at?: string;
  send_error?: string;
}

export interface Note {
  id: string;
  thread_id: string;
  content: string;
  color: string;
  is_pinned: boolean;
  created_at: string;
  updated_at: string;
}

export interface Template {
  id: string;
  name: string;
  subject: string;
  body_html: string;
  created_at: string;
  updated_at: string;
}

export interface AIConfig {
  base_url: string;
  has_api_key: boolean;
  chat_model: string;
  classify_model: string;
  user_agent: string;
  embedding_base_url: string;
  has_embedding_api_key: boolean;
  embedding_model: string;
  embedding_user_agent: string;
  jev_enabled?: boolean;
  jev_base_url?: string;
  has_jev_api_key?: boolean;
  jev_model?: string;
}

export interface JevProbeResult {
  ok: boolean;
  base_url: string;
  requested_model: string;
  resolved_model: string;
  latency_ms: number;
}

export interface PiModelCompat {
  max_tokens_field?: string;
  supports_store?: boolean;
  supports_developer_role?: boolean;
  supports_reasoning_effort?: boolean;
  supports_usage_in_streaming?: boolean;
  supports_strict_mode?: boolean;
  requires_reasoning_content_on_assistant_messages?: boolean;
  thinking_format?: string;
}

export interface PiModelMeta {
  id: string;
  name: string;
  provider: string;
  api: string;
  base_url?: string;
  reasoning: boolean;
  input: string[];
  context_window: number;
  max_tokens: number;
  thinking_level_map?: Record<string, string | null>;
  compat?: PiModelCompat;
}

export interface PiModelMatch {
  matched: boolean;
  source?: 'provider_url' | 'openrouter_exact' | 'canonical_exact' | string;
  catalog_version: string;
  provider?: string;
  model?: PiModelMeta;
}

export interface PiCatalogInfo {
  source: string;
  version: string;
  provider_count: number;
  model_count: number;
}

export interface ProbedModel {
  id: string;
  owned_by?: string;
  recommended?: boolean;
  pi_match: PiModelMatch;
}

export interface ProbeModelsResult {
  kind: 'chat' | 'embedding';
  base_url: string;
  detected_provider?: string;
  catalog: PiCatalogInfo;
  total: number;
  matched_pi_count: number;
  models: ProbedModel[];
}

export interface AIConfigResponse {
  config: AIConfig;
  default_user_agent: string;
  catalog: PiCatalogInfo;
  detected_provider?: string;
  chat_model_meta: PiModelMatch;
  classify_model_meta: PiModelMatch;
  suggested_chat_models?: PiModelMeta[];
}

export interface ModelLookupResponse {
  base_url: string;
  detected_provider?: string;
  catalog: PiCatalogInfo;
  match: PiModelMatch;
  suggested_models?: PiModelMeta[];
}

export interface EmbeddingModelRecord {
  id: number;
  base_url: string;
  model_name: string;
  dimensions: number;
  index_name: string;
  status: 'building' | 'active' | 'deprecated' | 'failed';
  total_messages: number;
  done_messages: number;
  last_error?: string;
  activated_at?: string;
  created_at: string;
}

export interface AIClassificationStats {
  inbox_total: number;
  inbox_classified: number;
  inbox_unclassified: number;
  running: boolean;
  done: number;
  total: number;
  last_error?: string;
}

export interface AIStatus {
  configured: boolean;
  ai_disabled?: boolean;
  site_configured?: boolean;
  mode?: 'site' | 'byok';
  allow_byok?: boolean;
  embedding_configured?: boolean;
  chat_model: string;
  classify_model?: string;
  embedding_active?: EmbeddingModelRecord | null;
  classification?: AIClassificationStats | null;
}

export interface SearchHit {
  otp_code?: string;
  unread_count?: number;
  thread_id: string;
  message_id: string;
  account_id: string;
  account_email: string;
  subject: string;
  from_name: string;
  from_email: string;
  snippet: string;
  sent_at: string;
  score: number;
  match_source: 'hybrid' | 'semantic' | 'keyword';
}

export interface AIConversation {
  id: string;
  title: string;
  context_thread_id?: string;
  created_at: string;
  updated_at: string;
}

export interface AIChatMessage {
  id: string;
  role: 'user' | 'assistant' | 'tool';
  content: string;
  tool_calls?: { name: string; result?: string }[];
  created_at: string;
}

export interface ComposeAssistResult {
  subject: string;
  body_html: string;
  body_text: string;
}

export type APITokenScope = 'read_only' | 'draft_only' | 'confirm_write' | 'full';

export interface APIToken {
  id: string;
  name: string;
  token_prefix: string;
  scope: APITokenScope;
  allowed_account_ids?: string[];
  apply_privacy_filter?: boolean;
  last_used_at?: string;
  expires_at?: string;
  revoked_at?: string;
  created_at: string;
}

export interface MCPPendingAction {
  id: string;
  token_id: string;
  tool_name: string;
  payload: Record<string, unknown>;
  status: 'pending' | 'executed' | 'rejected' | 'expired' | 'failed';
  result_text?: string;
  expires_at: string;
  decided_at?: string;
  created_at: string;
}

export interface SendEmailInput {
  account_id: string;
  from_alias?: string;
  to: string[];
  cc?: string[];
  bcc?: string[];
  subject: string;
  body_html: string;
  body_text: string;
  in_reply_to?: string;
  references?: string[];
  attachment_ids?: string[];
  draft_id?: string;
  scheduled_at?: string;
  followup_at?: string | null;
  undo_seconds?: number;
}

export interface SubscriptionItem {
  sender_email: string;
  sender_name: string;
  total_messages: number;
  unread_messages: number;
  read_rate_pct: number;
  latest_sent_at: string;
  latest_thread_id: string;
  supports_one_click: boolean;
  unsubscribe_url: string;
  already_unsubscribed: boolean;
}

export interface BulkUnsubscribeFailure {
  sender_email: string;
  error: string;
}

export interface BulkUnsubscribeManualItem {
  sender_email: string;
  method: 'mailto' | 'url';
  target: string;
}

export interface BulkUnsubscribeResult {
  unsubscribed_count: number;
  archived_threads: number;
  failed: BulkUnsubscribeFailure[];
  manual_required: BulkUnsubscribeManualItem[];
}

export interface ScreenerPendingItem {
  sender_email: string;
  sender_name: string;
  thread_count: number;
  latest_subject: string;
  latest_snippet: string;
  latest_at: string;
  latest_thread_id: string;
}

export interface ScreenerRuleItem {
  id: string;
  sender_match: string;
  decision: 'allow' | 'block';
  display_name: string;
  sample_subj: string;
  updated_at: string;
}

export interface ScreenerOverview {
  enabled: boolean;
  pending: ScreenerPendingItem[];
  rules: ScreenerRuleItem[];
}

export interface FeedItem {
  thread_id: string;
  message_id: string;
  account_id: string;
  account_email: string;
  account_name: string;
  account_color: string;
  subject: string;
  from_name: string;
  from_email: string;
  sent_at: string;
  is_read: boolean;
  is_starred: boolean;
  snippet: string;
  body_html: string;
  body_text: string;
  list_unsubscribe_url: string;
  list_unsubscribe_post: boolean;
  attachments: AttachmentMeta[];
}

export type FolderKey =
  | 'inbox'
  | 'screener'
  | 'feed'
  | 'digests'
  | 'snoozed'
  | 'awaiting'
  | 'starred'
  | 'sent'
  | 'drafts'
  | 'archive'
  | 'spam'
  | 'trash'
  | 'all';
