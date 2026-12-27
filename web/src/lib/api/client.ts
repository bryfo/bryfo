import type {
  AccountImportResult,
  AIChatMessage,
  AIConfig,
  AIConfigResponse,
  AIConversation,
  AIStatus,
  APIToken,
  APITokenScope,
  AuthProvidersInfo,
  BackfillResponse,
  ComposeAssistResult,
  Contact,
  CustomFolder,
  Draft,
  EmbeddingModelRecord,
  Invite,
  JevProbeResult,
  Label,
  MailAccount,
  MailOAuthProviderInfo,
  MCPPendingAction,
  MigrationExportScope,
  MigrationRestoreSummary,
  ModelLookupResponse,
  Note,
  PiModelMatch,
  PrivacyTryItResult,
  ProbeModelsResult,
  ProviderPreset,
  PushPreferences,
  ScheduledMessage,
  SearchHit,
  SendEmailResponse,
  Template,
  ThreadDetail,
  ThreadSummary,
  TOTPSetupResponse,
  UnreadSummary,
  UploadedBlob,
  User,
  UserSession,
} from './types';

import { getActiveLocale, translateErrorCode } from '@/shared/i18n';
import { webBuildMonitor } from '@/lib/pwa/webBuild';

let stepUpTokenValue = '';
let stepUpTokenExpiresAt = 0;

export function setStepUpToken(token: string, ttlSeconds = 600) {
  stepUpTokenValue = token;
  stepUpTokenExpiresAt = Date.now() + ttlSeconds * 1000;
}

export function getStepUpToken(): string {
  if (!stepUpTokenValue || Date.now() >= stepUpTokenExpiresAt) {
    stepUpTokenValue = '';
    stepUpTokenExpiresAt = 0;
    return '';
  }
  return stepUpTokenValue;
}

export function clearStepUpToken() {
  stepUpTokenValue = '';
  stepUpTokenExpiresAt = 0;
}

export class ApiError extends Error {
  status: number;
  code: string;
  details?: Record<string, unknown>;
  constructor(status: number, message: string, code = '', details?: Record<string, unknown>) {
    super(message);
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

function getBrowserTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || '';
  } catch {
    return '';
  }
}

export async function apiRequest<T>(path: string, init?: RequestInit): Promise<T> {
  const isFormData = init?.body instanceof FormData;
  const tz = getBrowserTimezone();
  const headers: Record<string, string> = {
    'Accept-Language': getActiveLocale(),
    ...(tz ? { 'X-Bryfo-Timezone': tz } : {}),
    ...(isFormData ? {} : { 'Content-Type': 'application/json' }),
  };
  const stepUp = getStepUpToken();
  if (
    stepUp &&
    (path.startsWith('/admin') ||
      path === '/auth/totp/recovery-codes' ||
      path === '/auth/account/delete' ||
      path.startsWith('/auth/passkeys/') ||
      path === '/account/export' ||
      path.startsWith('/account/export?') ||
      path === '/account/restore' ||
      path === '/mcp/tokens' ||
      path.startsWith('/mcp/tokens/') ||
      path.startsWith('/mailserver/'))
  ) {
    headers['X-Bryfo-Step-Up'] = stepUp;
  }
  const res = await fetch(`/api/v1${path}`, {
    credentials: 'include',
    ...init,
    headers: {
      ...headers,
      ...(init?.headers as Record<string, string> | undefined),
    },
  });
  webBuildMonitor.observeHeaders(res.headers);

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
    if (
      res.status === 401 ||
      (res.status === 403 && (code === 'STEP_UP_REQUIRED' || code === 'STEP_UP_REAUTH_REQUIRED'))
    ) {
      clearStepUpToken();
    }
    const localized = code ? translateErrorCode(code, msg) : msg;
    throw new ApiError(res.status, localized, code, details);
  }
  return (await res.json()) as T;
}

const request = apiRequest;

export const api = {
  // Auth & TOTP & OIDC
  authProviders: () => request<AuthProvidersInfo>('/auth/providers'),
  me: () => request<{ user: User }>('/auth/me'),
  login: (email: string, password: string, totp_code?: string) =>
    request<{ user?: User; totp_required?: boolean }>('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ email, password, totp_code }),
    }),
  completeOIDCTOTP: (challenge_token: string, totp_code: string) =>
    request<{ user: User }>('/auth/oidc/totp', {
      method: 'POST',
      body: JSON.stringify({ challenge_token, totp_code }),
    }),
  exchangeDesktopOIDC: (ticket: string, code_verifier: string) =>
    request<{ user?: User; totp_required?: boolean; challenge_token?: string }>('/auth/desktop/exchange', {
      method: 'POST',
      body: JSON.stringify({ ticket, code_verifier }),
    }),
  register: (payload: {
    email: string;
    display_name: string;
    password: string;
    invite_code: string;
    tos_accepted?: boolean;
    tos_version?: string;
  }) =>
    request<{ user: User }>('/auth/register', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  logout: () => request<{ ok: boolean }>('/auth/logout', { method: 'POST' }),
  deleteMyAccount: (confirmation: string) =>
    request<{ ok: boolean }>('/auth/account/delete', {
      method: 'POST',
      body: JSON.stringify({ confirmation }),
    }),
  exportAccountArchiveUrl: (scope?: MigrationExportScope) =>
    scope
      ? `/api/v1/account/export?scope=${encodeURIComponent(scope)}`
      : '/api/v1/account/export',
  importAccountArchive: (accountId: string, file: File) => {
    const fd = new FormData();
    fd.append('account_id', accountId);
    fd.append('file', file);
    return request<{ result: AccountImportResult }>('/account/import', {
      method: 'POST',
      body: fd,
    });
  },
  restoreAccountMigration: (opts: {
    file: File;
    restoreConfig: boolean;
    restoreMail: boolean;
    passphrase?: string;
    skipCredentials?: boolean;
  }) => {
    const fd = new FormData();
    fd.append('file', opts.file);
    fd.append('restore_config', opts.restoreConfig ? 'true' : 'false');
    fd.append('restore_mail', opts.restoreMail ? 'true' : 'false');
    if (opts.passphrase && opts.passphrase.length > 0) {
      fd.append('passphrase', opts.passphrase);
    }
    if (opts.skipCredentials) {
      fd.append('skip_credentials', 'true');
    }
    return request<{ result: MigrationRestoreSummary }>('/account/restore', {
      method: 'POST',
      body: fd,
    });
  },
  setupTOTP: () => request<TOTPSetupResponse>('/auth/totp/setup', { method: 'POST' }),
  enableTOTP: (code: string) =>
    request<{ ok: boolean }>('/auth/totp/enable', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),
  disableTOTP: (code: string) =>
    request<{ ok: boolean }>('/auth/totp/disable', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),
  listMySessions: () => request<{ sessions: UserSession[] }>('/security/sessions'),
  revokeMySession: (hash: string) =>
    request<{ ok: boolean }>(`/security/sessions/${encodeURIComponent(hash)}`, { method: 'DELETE' }),

  // Admin: Invites, Users, AI Config, Embeddings
  listInvites: () => request<{ invites: Invite[] }>('/admin/invites'),
  createInvite: (max_uses: number, expires_in_hours: number) =>
    request<{ code: string; invite: Invite }>('/admin/invites', {
      method: 'POST',
      body: JSON.stringify({ max_uses, expires_in_hours }),
    }),
  revokeInvite: (id: string) => request<{ ok: boolean }>(`/admin/invites/${id}`, { method: 'DELETE' }),
  listUsers: () => request<{ users: User[] }>('/admin/users'),
  getAIConfig: () => request<AIConfigResponse>('/admin/ai/config'),
  updateAIConfig: (payload: {
    base_url?: string;
    api_key?: string;
    chat_model?: string;
    classify_model?: string;
    user_agent?: string;
    embedding_base_url?: string;
    embedding_api_key?: string;
    embedding_model?: string;
    embedding_user_agent?: string;
    jev_enabled?: boolean;
    jev_base_url?: string;
    jev_api_key?: string;
    clear_jev_api_key?: boolean;
    jev_model?: string;
  }) =>
    request<{
      config: AIConfig;
      chat_model_meta?: PiModelMatch;
      classify_model_meta?: PiModelMatch;
      classify_queued?: number;
    }>('/admin/ai/config', {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  probeJev: (payload: {
    base_url?: string;
    api_key?: string;
    model?: string;
    user_agent?: string;
  }) =>
    request<JevProbeResult>('/admin/ai/jev/probe', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  probeAIModels: (payload: {
    kind: 'chat' | 'embedding';
    base_url?: string;
    api_key?: string;
    user_agent?: string;
  }) =>
    request<ProbeModelsResult>('/admin/ai/models/probe', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  lookupAIModel: (base_url: string, model: string) => {
    const sp = new URLSearchParams();
    if (base_url.trim()) sp.set('base_url', base_url.trim());
    if (model.trim()) sp.set('model', model.trim());
    return request<ModelLookupResponse>(`/admin/ai/models/lookup?${sp.toString()}`);
  },
  adminClassifyHistory: (force = false) =>
    request<{ queued: number }>('/admin/ai/classify', {
      method: 'POST',
      body: JSON.stringify({ force }),
    }),
  listEmbeddingModels: () => request<{ models: EmbeddingModelRecord[] }>('/admin/ai/embeddings'),
  reindexEmbeddings: (payload: { model_name?: string; base_url?: string; wipe_old?: boolean }) =>
    request<{ model: EmbeddingModelRecord }>('/admin/ai/embeddings/reindex', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteEmbeddingModel: (id: number) =>
    request<{ ok: boolean }>(`/admin/ai/embeddings/${id}`, { method: 'DELETE' }),

  // Accounts & XOAUTH2
  presets: () => request<{ presets: ProviderPreset[] }>('/accounts/presets'),
  mailOAuthProviders: () => request<{ providers: MailOAuthProviderInfo[] }>('/accounts/oauth/providers'),
  startDesktopMailOAuth: (provider: string) =>
    request<{ auth_url: string }>(`/accounts/oauth/${encodeURIComponent(provider)}/start?client=desktop`),
  listAccounts: () => request<{ accounts: MailAccount[] }>('/accounts'),
  addAccount: (payload: {
    email: string;
    display_name: string;
    provider_preset: string;
    imap_host: string;
    imap_port: number;
    imap_security: 'tls' | 'starttls';
    smtp_host: string;
    smtp_port: number;
    smtp_security: 'tls' | 'starttls';
    username: string;
    password: string;
    server_saves_sent?: boolean;
    color_hex: string;
  }) =>
    request<{ account: MailAccount }>('/accounts', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateAccount: (
    id: string,
    payload: {
      display_name?: string;
      color_hex?: string;
      password?: string;
      server_saves_sent?: boolean;
      paused?: boolean;
    },
  ) =>
    request<{ account: MailAccount }>(`/accounts/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteAccount: (id: string) => request<{ ok: boolean }>(`/accounts/${id}`, { method: 'DELETE' }),
  syncAccount: (id: string) => request<{ queued: boolean }>(`/accounts/${id}/sync`, { method: 'POST' }),
  backfillAccount: (id: string, opts?: { folder_role?: string; async?: boolean }) =>
    request<BackfillResponse>(`/accounts/${id}/backfill`, {
      method: 'POST',
      body: opts ? JSON.stringify(opts) : undefined,
    }),

  // Mail & Threads & Snooze & Labels
  unreadSummary: (scope?: string) =>
    request<UnreadSummary>(
      scope && scope !== 'all' ? `/unread?scope=${encodeURIComponent(scope)}` : '/unread',
    ),
  listThreads: (params: {
    scope: string;
    folder: string;
    folder_id?: string;
    category?: string;
    label_id?: string;
    q?: string;
    limit?: number;
    offset?: number;
  }) => {
    const sp = new URLSearchParams();
    sp.set('scope', params.scope);
    sp.set('folder', params.folder);
    if (params.folder_id) sp.set('folder_id', params.folder_id);
    if (params.category && params.category !== 'all') sp.set('category', params.category);
    if (params.label_id) sp.set('label_id', params.label_id);
    if (params.q) sp.set('q', params.q);
    if (params.limit) sp.set('limit', String(params.limit));
    if (params.offset) sp.set('offset', String(params.offset));
    return request<{ threads: ThreadSummary[] }>(`/threads?${sp.toString()}`);
  },
  listFolders: (account_id?: string) =>
    request<{ folders: CustomFolder[] }>(
      account_id ? `/folders?account_id=${encodeURIComponent(account_id)}` : '/folders',
    ),
  createFolder: (payload: { account_id: string; name: string }) =>
    request<{ folder: CustomFolder }>('/folders', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  renameFolder: (id: string, name: string) =>
    request<{ folder: CustomFolder }>(`/folders/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ name }),
    }),
  deleteFolder: (id: string) =>
    request<{ ok: boolean }>(`/folders/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  moveThreadsToFolder: (thread_ids: string[], folder_id: string) =>
    request<{ ok: boolean }>('/threads/move-folder', {
      method: 'POST',
      body: JSON.stringify({ thread_ids, folder_id }),
    }),
  listContacts: (q = '', limit = 50) => {
    const sp = new URLSearchParams();
    if (q) sp.set('q', q);
    if (limit) sp.set('limit', String(limit));
    return request<{ contacts: Contact[] }>(`/contacts?${sp.toString()}`);
  },
  upsertContact: (payload: { email: string; display_name?: string; notes?: string }) =>
    request<{ contact: Contact }>('/contacts', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteContact: (id: string) =>
    request<{ ok: boolean }>(`/contacts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  rsvpMessage: (messageId: string, status: 'ACCEPTED' | 'TENTATIVE' | 'DECLINED') =>
    request<{ ok: boolean; status: string }>(`/messages/${encodeURIComponent(messageId)}/rsvp`, {
      method: 'POST',
      body: JSON.stringify({ status }),
    }),
  getAttachmentUrl: (id: string, preview = false, download = false) => {
    const base = `/api/v1/attachments/${encodeURIComponent(id)}`;
    if (preview) return `${base}?preview=1`;
    if (download) return `${base}?download=1`;
    return base;
  },
  getThread: (id: string) => request<ThreadDetail>(`/threads/${id}`),
  batchUpdateThreads: (thread_ids: string[], action: string) =>
    request<{ ok: boolean }>('/threads/batch', {
      method: 'PATCH',
      body: JSON.stringify({ thread_ids, action }),
    }),
    snoozeThread: (id: string, until: string | null) =>
      request<{ ok: boolean }>(`/threads/${id}/snooze`, {
        method: 'POST',
        body: JSON.stringify({ until }),
      }),
    setThreadFollowup: (id: string, followup_at: string | null) =>
      request<{ ok: boolean; followup_at?: string | null }>(`/threads/${id}/followup`, {
        method: 'POST',
        body: JSON.stringify({ followup_at }),
      }),
  addThreadLabel: (threadId: string, labelId: string) =>
    request<{ ok: boolean }>(`/threads/${threadId}/labels/${labelId}`, { method: 'POST' }),
  removeThreadLabel: (threadId: string, labelId: string) =>
    request<{ ok: boolean }>(`/threads/${threadId}/labels/${labelId}`, { method: 'DELETE' }),

  // Drafts, Scheduled Send, Send, Attachments
  listDrafts: () => request<{ drafts: Draft[] }>('/drafts'),
  createDraft: (payload: {
    account_id: string;
    from_alias?: string;
    thread_id?: string;
    to: string[];
    cc?: string[];
    bcc?: string[];
    subject: string;
    body_html: string;
    body_text: string;
    in_reply_to?: string;
    references?: string[];
    attachment_ids?: string[];
  }) =>
    request<{ draft: Draft }>('/drafts', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateDraft: (
    id: string,
    payload: {
      account_id: string;
      from_alias?: string;
      thread_id?: string;
      to: string[];
      cc?: string[];
      bcc?: string[];
      subject: string;
      body_html: string;
      body_text: string;
      in_reply_to?: string;
      references?: string[];
      attachment_ids?: string[];
    },
  ) =>
    request<{ draft: Draft }>(`/drafts/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteDraft: (id: string) => request<{ ok: boolean }>(`/drafts/${id}`, { method: 'DELETE' }),
  listScheduled: () => request<{ scheduled: ScheduledMessage[] }>('/messages/scheduled'),
  cancelScheduled: (id: string) =>
    request<{ ok: boolean }>(`/messages/${id}/cancel-schedule`, { method: 'POST' }),
  sendEmail: (payload: {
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
  }) =>
    request<SendEmailResponse>('/messages/send', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  uploadAttachment: (file: File) => {
    const fd = new FormData();
    fd.append('file', file);
    return request<{ attachment: UploadedBlob }>('/attachments', {
      method: 'POST',
      body: fd,
    });
  },

  // Labels
  listLabels: () => request<{ labels: Label[] }>('/labels'),
  createLabel: (name: string, color_hex: string) =>
    request<{ label: Label }>('/labels', {
      method: 'POST',
      body: JSON.stringify({ name, color_hex }),
    }),
  deleteLabel: (id: string) => request<{ ok: boolean }>(`/labels/${id}`, { method: 'DELETE' }),

  // Notes
  listThreadNotes: (threadId: string) => request<{ notes: Note[] }>(`/threads/${threadId}/notes`),
  createNote: (threadId: string, payload: { content: string; color?: string; is_pinned?: boolean }) =>
    request<{ note: Note }>(`/threads/${threadId}/notes`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateNote: (noteId: string, payload: { content: string; color?: string; is_pinned?: boolean }) =>
    request<{ note: Note }>(`/notes/${noteId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteNote: (noteId: string) => request<{ ok: boolean }>(`/notes/${noteId}`, { method: 'DELETE' }),

  // Templates
  listTemplates: () => request<{ templates: Template[] }>('/templates'),
  createTemplate: (payload: { name: string; subject: string; body_html: string }) =>
    request<{ template: Template }>('/templates', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateTemplate: (id: string, payload: { name: string; subject: string; body_html: string }) =>
    request<{ template: Template }>(`/templates/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteTemplate: (id: string) => request<{ ok: boolean }>(`/templates/${id}`, { method: 'DELETE' }),

  // Web Push & Preferences
  getVAPIDKey: () => request<{ public_key: string }>('/push/vapid-key'),
  getPushPreferences: () => request<{ preferences: PushPreferences }>('/push/preferences'),
  savePushPreferences: (prefs: Partial<PushPreferences>) =>
    request<{ preferences: PushPreferences }>('/push/preferences', {
      method: 'PUT',
      body: JSON.stringify(prefs),
    }),
  subscribePush: (payload: { endpoint: string; keys: { p256dh: string; auth: string } }) =>
    request<{ ok: boolean }>('/push/subscribe', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  unsubscribePush: (endpoint: string) =>
    request<{ ok: boolean }>('/push/subscribe', {
      method: 'DELETE',
      body: JSON.stringify({ endpoint }),
    }),

  // AI
  aiStatus: () => request<AIStatus>('/ai/status'),
  classifyHistory: (force = false) =>
    request<{ queued: number }>('/ai/classify', {
      method: 'POST',
      body: JSON.stringify({ force }),
    }),
  hybridSearch: (q: string, limit = 10, accountId?: string) => {
    const sp = new URLSearchParams();
    sp.set('q', q);
    sp.set('limit', String(limit));
    if (accountId && accountId !== 'all') {
      sp.set('account_id', accountId);
    }
    return request<{ hits: SearchHit[] }>(`/ai/search?${sp.toString()}`);
  },
  listConversations: () => request<{ conversations: AIConversation[] }>('/ai/conversations'),
  createConversation: (title?: string, context_thread_id?: string) =>
    request<{ conversation: AIConversation }>('/ai/conversations', {
      method: 'POST',
      body: JSON.stringify({ title, context_thread_id }),
    }),
  getConversation: (id: string) =>
    request<{ conversation: AIConversation; messages: AIChatMessage[] }>(`/ai/conversations/${id}`),
  deleteConversation: (id: string) =>
    request<{ ok: boolean }>(`/ai/conversations/${id}`, { method: 'DELETE' }),
  summarizeThread: (threadId: string) =>
    request<{ summary: string }>(`/ai/summarize/${threadId}`, { method: 'POST' }),
  composeAssist: (payload: { instruction: string; draft_text?: string; context_thread_id?: string }) =>
    request<ComposeAssistResult>('/ai/compose', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // MCP Tokens & Pending Write Approvals & Privacy Try-It
  testMyPrivacyFilter: (payload: { text: string; overlay?: Record<string, unknown>; high_risk_only?: boolean }) =>
    request<PrivacyTryItResult>('/privacy/test', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  listAPITokens: () => request<{ tokens: APIToken[] }>('/mcp/tokens'),
  createAPIToken: (payload: {
    name: string;
    scope: APITokenScope;
    allowed_account_ids?: string[];
    apply_privacy_filter?: boolean;
    expires_in_days?: number;
  }) =>
    request<{ token: string; record: APIToken }>('/mcp/tokens', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateAPIToken: (id: string, payload: { apply_privacy_filter: boolean }) =>
    request<{ ok: boolean }>(`/mcp/tokens/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  revokeAPIToken: (id: string) => request<{ ok: boolean }>(`/mcp/tokens/${id}`, { method: 'DELETE' }),
  listMCPPending: () => request<{ actions: MCPPendingAction[] }>('/mcp/pending'),
  approveMCPPending: (id: string) =>
    request<{ action: MCPPendingAction }>(`/mcp/pending/${id}/approve`, { method: 'POST' }),
  rejectMCPPending: (id: string) =>
    request<{ ok: boolean }>(`/mcp/pending/${id}/reject`, { method: 'POST' }),
};

export async function streamAIChat(
  convId: string,
  payload: { content: string; context_thread_id?: string },
  onEvent: (event: string, data: Record<string, unknown>) => void,
  signal?: AbortSignal,
): Promise<void> {
  const tz = getBrowserTimezone();
  const res = await fetch(`/api/v1/ai/conversations/${convId}/messages`, {
    method: 'POST',
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      'Accept-Language': getActiveLocale(),
      ...(tz ? { 'X-Bryfo-Timezone': tz } : {}),
    },
    body: JSON.stringify(payload),
    signal,
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    let code = '';
    let details: Record<string, unknown> | undefined;
    try {
      const b = (await res.json()) as { code?: string; error?: string; details?: Record<string, unknown> };
      if (b.code) code = b.code;
      if (b.error) msg = b.error;
      if (b.details) details = b.details;
    } catch {
      // ignore
    }
    throw new ApiError(res.status, code ? translateErrorCode(code, msg) : msg, code, details);
  }
  const reader = res.body?.getReader();
  if (!reader) return;
  const decoder = new TextDecoder();
  let buf = '';
  let currentEvent = 'message';

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    buf += decoder.decode(value, { stream: true });
    const lines = buf.split('\n');
    buf = lines.pop() ?? '';
    for (const rawLine of lines) {
      const line = rawLine.trimEnd();
      if (line.startsWith('event:')) {
        currentEvent = line.slice(6).trim();
      } else if (line.startsWith('data:')) {
        const dataStr = line.slice(5).trim();
        try {
          onEvent(currentEvent, JSON.parse(dataStr) as Record<string, unknown>);
        } catch {
          onEvent(currentEvent, { raw: dataStr });
        }
      } else if (line === '') {
        currentEvent = 'message';
      }
    }
  }
}

export type SSEConnectionState = 'connecting' | 'connected' | 'reconnecting';

export interface SubscribeEventsOptions {
  onReconnect?: () => void;
  onStatusChange?: (status: SSEConnectionState) => void;
}

export function subscribeEvents(
  onEvent: (type: string, data: unknown) => void,
  options?: SubscribeEventsOptions,
): () => void {
  const es = new EventSource('/api/v1/events', { withCredentials: true });
  let hasConnectedOnce = false;
  let disconnected = false;
  options?.onStatusChange?.('connecting');

  es.onopen = () => {
    options?.onStatusChange?.('connected');
    if (hasConnectedOnce && disconnected) {
      disconnected = false;
      options?.onReconnect?.();
    }
    hasConnectedOnce = true;
  };

  es.onerror = () => {
    disconnected = true;
    options?.onStatusChange?.('reconnecting');
  };

  const types = [
    'mail.new',
    'mail.otp',
    'mail.send_failed',
    'thread.updated',
    'account.sync_status',
    'ai.classified',
    'ai.classify_progress',
    'ai.reindex_progress',
    'ai.digest_ready',
    'mcp.pending_action',
    'billing.updated',
    'billing.expiry_notice',
  ];
  for (const t of types) {
    es.addEventListener(t, (ev) => {
      try {
        onEvent(t, JSON.parse((ev as MessageEvent).data));
      } catch {
        onEvent(t, null);
      }
    });
  }
  return () => es.close();
}
