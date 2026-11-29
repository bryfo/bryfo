import { ApiError, apiRequest } from './client';
import type {
  BackfillResponse,
  BulkUnsubscribeResult,
  FeedItem,
  PrivacyAlias,
  PrivacyAliasProviderView,
  ScreenerOverview,
  SubscriptionItem,
  TrustedSender,
  UnsubscribeResult,
} from './types';

export type {
  BulkUnsubscribeFailure,
  BulkUnsubscribeManualItem,
  BulkUnsubscribeResult,
  FeedItem,
  ScreenerOverview,
  ScreenerPendingItem,
  ScreenerRuleItem,
  SubscriptionItem,
} from './types';

export function buildProxyImageUrl(rawUrl: string): string {
  return `/api/v1/proxy/image?url=${encodeURIComponent(rawUrl)}`;
}

export const mailUxApi = {
  // 1.7 Trusted senders for remote image privacy shield
  listTrustedSenders: () =>
    apiRequest<{ trusted_senders: TrustedSender[] }>('/privacy/trusted-senders'),

  addTrustedSender: (sender_pattern: string) =>
    apiRequest<{ trusted_sender: TrustedSender }>('/privacy/trusted-senders', {
      method: 'POST',
      body: JSON.stringify({ sender_pattern }),
    }),

  deleteTrustedSender: (params: { id?: string; sender_pattern?: string }) => {
    if (params.id) {
      return apiRequest<{ ok: boolean }>(`/privacy/trusted-senders/${encodeURIComponent(params.id)}`, {
        method: 'DELETE',
      });
    }
    const sp = new URLSearchParams();
    if (params.sender_pattern) sp.set('sender_pattern', params.sender_pattern);
    return apiRequest<{ ok: boolean }>(`/privacy/trusted-senders?${sp.toString()}`, {
      method: 'DELETE',
    });
  },

  // 1.8 One-click unsubscribe & Undo Send & Permanent thread delete
  unsubscribeThread: (threadId: string) =>
    apiRequest<UnsubscribeResult>(`/threads/${encodeURIComponent(threadId)}/unsubscribe`, {
      method: 'POST',
    }),

  cancelUndoSend: (token: string) =>
    apiRequest<{ ok: boolean; status: string; draft_id: string }>(
      `/send/cancel/${encodeURIComponent(token)}`,
      { method: 'POST' },
    ),

  deleteThreadPermanent: (threadId: string) =>
    apiRequest<{ ok: boolean }>(`/threads/${encodeURIComponent(threadId)}`, {
      method: 'DELETE',
    }),

  // 1.3 Multi-folder historical backfill
  backfillAccountRole: (accountId: string, folderRole = 'inbox', asyncMode = false) =>
    apiRequest<BackfillResponse>(`/accounts/${encodeURIComponent(accountId)}/backfill`, {
      method: 'POST',
      body: JSON.stringify({ folder_role: folderRole, async: asyncMode }),
    }),

  // 1.12 Raw EML viewer (returns plain text)
  getRawMessage: async (messageId: string): Promise<string> => {
    const res = await fetch(`/api/v1/messages/${encodeURIComponent(messageId)}/raw`, {
      credentials: 'include',
    });
    if (!res.ok) {
      let msg = `HTTP ${res.status}`;
      try {
        const body = (await res.json()) as { error?: string };
        if (body.error) msg = body.error;
      } catch {
        // non-JSON error
      }
      throw new ApiError(res.status, msg);
    }
    return await res.text();
  },

  // 1.13 Privacy alias generator (SimpleLogin / Addy.io)
  getAliasProvider: () => apiRequest<PrivacyAliasProviderView>('/aliases/provider'),

  listPrivacyAliases: () => apiRequest<{ aliases: PrivacyAlias[] }>('/aliases'),

  createPrivacyAlias: (payload?: {
    note?: string;
    description?: string;
    prefix?: string;
    domain?: string;
  }) =>
    apiRequest<{ alias: PrivacyAlias }>('/aliases', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    }),

  // M5 Subscriptions & Bulk Unsubscriber
  listSubscriptions: () =>
    apiRequest<{ subscriptions: SubscriptionItem[] }>('/subscriptions'),

  bulkUnsubscribe: (payload: { sender_emails: string[]; archive_existing: boolean }) =>
    apiRequest<BulkUnsubscribeResult>('/subscriptions/bulk-unsubscribe', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // M5 Follow-up Reminders
  setThreadFollowup: (threadId: string, followup_at: string | null) =>
    apiRequest<{ ok: boolean; followup_at?: string | null }>(
      `/threads/${encodeURIComponent(threadId)}/followup`,
      {
        method: 'POST',
        body: JSON.stringify({ followup_at }),
      },
    ),

  // M5 The Screener Gatekeeper
  getScreener: () => apiRequest<ScreenerOverview>('/screener'),

  updateScreenerSettings: (enabled: boolean) =>
    apiRequest<{ enabled: boolean }>('/screener/settings', {
      method: 'PUT',
      body: JSON.stringify({ enabled }),
    }),

  decideScreenerSender: (payload: { sender_match: string; decision: 'allow' | 'block' }) =>
    apiRequest<{ ok: boolean; affected_threads: number }>('/screener/decide', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  deleteScreenerSender: (id: string) =>
    apiRequest<{ ok: boolean }>(`/screener/senders/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  // M6 Newsletter Magazine Stream (The Feed)
  listFeed: (params?: {
    scope?: string;
    unread_only?: boolean;
    limit?: number;
    offset?: number;
  }) => {
    const sp = new URLSearchParams();
    if (params?.scope) sp.set('scope', params.scope);
    if (params?.unread_only) sp.set('unread_only', 'true');
    if (params?.limit !== undefined) sp.set('limit', String(params.limit));
    if (params?.offset !== undefined) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return apiRequest<{ items: FeedItem[] }>(qs ? `/feed?${qs}` : '/feed');
  },
};
