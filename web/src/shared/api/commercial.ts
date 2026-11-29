import type { MailRuleInput, SystemStatus } from '@/lib/api/adminExtras';
import { apiRequest } from '@/lib/api/client';
import type { MailAccount, PrivacyTryItResult, ProbeModelsResult, User } from '@/lib/api/types';
import { getActiveLocale } from '@/shared/i18n';

export function formatCurrencyAmount(cents: number, currency?: string): string {
  const safeCents = Number.isFinite(cents) ? cents : 0;
  const code = (currency || 'CNY').trim().toUpperCase();
  const absUnits = Math.abs(safeCents) / 100;
  const sign = safeCents < 0 ? '-' : '';
  const digits = Math.abs(safeCents) % 100 === 0 ? 0 : 2;
  const numStr = new Intl.NumberFormat(getActiveLocale(), {
    minimumFractionDigits: digits,
    maximumFractionDigits: 2,
  }).format(absUnits);
  if (code === 'USD') {
    return `${sign}$${numStr}`;
  }
  if (code === 'CNY') {
    return `${sign}¥${numStr}`;
  }
  try {
    return new Intl.NumberFormat(getActiveLocale(), {
      style: 'currency',
      currency: code,
      minimumFractionDigits: digits,
      maximumFractionDigits: 2,
    }).format(safeCents / 100);
  } catch {
    return `${sign}${code} ${numStr}`;
  }
}

export interface Plan {
  id: string;
  name: string;
  description: string;
  monthly_price_cents: number;
  yearly_price_cents: number;
  monthly_usd_cents?: number;
  yearly_usd_cents?: number;
  max_mail_accounts: number;
  storage_quota_bytes: number;
  monthly_bonus_credits: number;
  monthly_free_classifications: number;
  allow_byok: boolean;
  allow_mcp: boolean;
  allow_personal_privacy: boolean;
  history_backfill_limit: number;
  max_recipients_per_email?: number;
  daily_send_limit?: number;
  is_active: boolean;
  sort_order: number;
  active_subscribers?: number;
  updated_at?: string;
}

export interface UserSubscription {
  user_id: string;
  plan_id: string;
  status: string;
  current_period_start: string;
  current_period_end?: string;
  paid_amount_cents?: number;
  paid_currency?: string;
  scheduled_plan_id?: string;
  grace_period_end?: string;
  stripe_customer_id?: string;
  stripe_subscription_id?: string;
  expiry_reminded_stage?: number;
  monthly_classify_used: number;
  monthly_classify_reset_at: string;
}

export interface CreditWallet {
  user_id: string;
  paid_credits: number;
  bonus_credits: number;
  total_credits: number;
  updated_at: string;
}

export interface CreditBucket {
  id: string;
  remaining_credits: number;
  expires_at: string;
  source: string;
}

export interface CreditLedgerEntry {
  id: string;
  user_id: string;
  delta_credits: number;
  balance_after: number;
  pool: string;
  reason: string;
  ref_id: string;
  idempotency_key: string;
  created_at: string;
}

export interface UserEntitlements {
  deployment_mode: 'self_hosted' | 'cloud';
  billing_enabled: boolean;
  in_grace_period?: boolean;
  plan: Plan;
  subscription: UserSubscription;
  wallet: CreditWallet;
  buckets: CreditBucket[];
  storage_used_bytes: number;
  storage_quota_bytes: number;
  ondemand_threshold_bytes: number;
  connected_accounts_count: number;
}

export interface EnabledPaymentProvider {
  provider: 'epay' | 'alipay' | 'wxpay';
  channels: Array<'alipay' | 'wxpay'>;
}

export interface BillingSummaryResponse {
  entitlements?: UserEntitlements;
  deployment_mode?: 'self_hosted' | 'cloud';
  billing_enabled?: boolean;
  stripe_enabled?: boolean;
  stripe_publishable_key?: string;
  payment_providers: EnabledPaymentProvider[];
}

export interface CreditPackage {
  id: string;
  name: string;
  description: string;
  price_cents: number;
  usd_price_cents?: number;
  credits_amount: number;
  bonus_credits: number;
  is_active: boolean;
  sort_order: number;
}

export interface PaymentOrder {
  id: string;
  order_no: string;
  invoice_no?: string;
  user_id: string;
  user_email?: string;
  provider: string;
  channel: string;
  product_type: 'credits_pack' | 'plan_monthly' | 'plan_yearly';
  product_id: string;
  currency?: string;
  amount_cents: number;
  proration_credit_cents?: number;
  credits_granted: number;
  plan_days: number;
  status: 'pending' | 'paid' | 'expired' | 'refunded';
  provider_trade_no?: string;
  pay_url?: string;
  qr_code?: string;
  paid_at?: string;
  refunded_at?: string;
  refund_reason?: string;
  expires_at: string;
  created_at: string;
}

export interface PlanChangePreview {
  current_plan_id: string;
  target_plan_id: string;
  billing_cycle: string;
  currency?: string;
  change_type: 'new' | 'renew' | 'upgrade' | 'downgrade' | 'same' | string;
  base_price_cents: number;
  proration_credit_cents: number;
  payable_cents: number;
  remaining_days: number;
  effective_at?: string;
  effective_immediate: boolean;
  target_plan_days: number;
}

export interface StripeSessionResult {
  session_id: string;
  url: string;
  order_no?: string;
}

export interface RedeemResult {
  reward_type: 'credits' | 'plan_days';
  credits_amount?: number;
  plan_id?: string;
  plan_days?: number;
  balance_after: number;
}

export interface AIModelPricing {
  model_id: string;
  display_name: string;
  enabled: boolean;
  min_plan_id: string;
  input_credits_per_1m: number;
  output_credits_per_1m: number;
  min_charge_credits: number;
  classify_fixed_credits: number;
  is_default_chat: boolean;
  is_default_classify: boolean;
}

export interface UserAIConfig {
  user_id: string;
  mode: 'site' | 'byok';
  site_chat_model: string;
  byok_base_url: string;
  byok_has_api_key: boolean;
  byok_chat_model: string;
  byok_classify_model: string;
  byok_user_agent: string;
  allow_byok: boolean;
  writing_style_enabled?: boolean;
  writing_style_profile?: string;
  writing_style_updated_at?: string;
  auto_predraft_enabled?: boolean;
  digest_enabled?: boolean;
}

export type MyAIConfig = UserAIConfig;

export interface DigestHighlight {
  thread_id: string;
  subject: string;
  from_name: string;
  from_email: string;
  category: string;
  action_needed: boolean;
  one_liner: string;
}

export interface DigestRecord {
  id: string;
  period_label: 'morning' | 'evening' | 'manual' | string;
  window_start: string;
  window_end: string;
  thread_count: number;
  summary_markdown: string;
  highlights: DigestHighlight[];
  created_at: string;
}

export interface LearnWritingStyleResult {
  writing_style_profile: string;
  sample_count: number;
  writing_style_enabled: boolean;
}

export interface UserPrivacyOverlay {
  enabled: boolean;
  mode: '' | 'obfuscate' | 'placeholder';
  allowlist: string[];
  custom_rules: Array<{
    id?: string;
    name: string;
    kind: string;
    pattern: string;
    enabled?: boolean;
  }>;
}

export interface AdminOverviewDay {
  date: string;
  revenue_cents: number;
  revenue_cny_cents?: number;
  revenue_usd_cents?: number;
  credits_used: number;
  new_users: number;
}

export interface AdminOverview {
  deployment_mode: 'self_hosted' | 'cloud';
  billing_enabled: boolean;
  total_users: number;
  active_mail_accounts: number;
  ai_requests_7d: number;
  credits_charged_7d: number;
  revenue_30d_cents: number;
  revenue_30d_cny_cents?: number;
  revenue_30d_usd_cents?: number;
  total_storage_used_bytes: number;
  remote_attachments_count: number;
  trend: AdminOverviewDay[];
}

export interface StripeGatewayConfig {
  enabled: boolean;
  publishable_key: string;
  secret_key?: string;
  has_secret_key?: boolean;
  webhook_secret?: string;
  has_webhook_secret?: boolean;
  currency: string;
  success_url?: string;
  cancel_url?: string;
  portal_return_url?: string;
}

export interface PaymentGatewayConfig {
  epay: {
    enabled: boolean;
    gateway_url: string;
    pid: string;
    key?: string;
    has_key?: boolean;
    notify_url: string;
    return_url: string;
  };
  alipay: {
    enabled: boolean;
    is_prod: boolean;
    app_id: string;
    private_key?: string;
    has_private_key?: boolean;
    alipay_public_key?: string;
    has_alipay_public_key?: boolean;
    notify_url: string;
    return_url: string;
  };
  wxpay: {
    enabled: boolean;
    mch_id: string;
    app_id: string;
    serial_no: string;
    apiv3_key?: string;
    has_apiv3_key?: boolean;
    private_key?: string;
    has_private_key?: boolean;
    notify_url: string;
  };
  stripe?: StripeGatewayConfig;
}

export interface RedeemCodeRecord {
  id: string;
  code_hint: string;
  batch_label?: string;
  reward_type: 'credits' | 'plan_days';
  credits_amount: number;
  plan_id: string;
  plan_days: number;
  max_uses: number;
  used_count: number;
  expires_at?: string;
  revoked_at?: string;
  created_at: string;
}

export interface RedeemCodeUsageRecord {
  id?: string;
  code_id: string;
  user_id: string;
  user_email: string;
  display_name?: string;
  redeemed_at: string;
}

export interface SitePolicy {
  open_registration: boolean;
  require_email_verify: boolean;
  deployment_mode: 'self_hosted' | 'cloud';
  billing_enabled: boolean;
  turnstile_configured: boolean;
  system_smtp_configured: boolean;
  sentry_configured: boolean;
  oidc_enabled: boolean;
  oidc_auto_register: boolean;
  idle_active_window_minutes: number;
  emergency_read_only?: boolean;
  outbound_smtp_paused?: boolean;
  mcp_disabled?: boolean;
  ai_disabled?: boolean;
  invite_and_oidc_register_paused?: boolean;
  maintenance_banner?: string;
}

export interface SitePolicyUpdatePayload {
  open_registration: boolean;
  require_email_verify: boolean;
  billing_enabled?: boolean;
  emergency_read_only?: boolean;
  outbound_smtp_paused?: boolean;
  mcp_disabled?: boolean;
  ai_disabled?: boolean;
  invite_and_oidc_register_paused?: boolean;
  maintenance_banner?: string;
}

export interface AdminStorageStatsResponse {
  dedup: {
    backend: string;
    unique_objects: number;
    total_references: number;
    stored_bytes: number;
    logical_bytes: number;
    saved_bytes: number;
    ephemeral_objects: number;
  };
  ondemand_threshold_bytes: number;
  system_status?: SystemStatus;
}

export const commercialApi = {
  // Cloud Auth
  registerCloud: (payload: {
    email: string;
    display_name: string;
    password: string;
    invite_code?: string;
    verify_code?: string;
    turnstile_token?: string;
    tos_accepted?: boolean;
    tos_version?: string;
  }) =>
    apiRequest<{ user: User }>('/auth/register', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  sendVerificationCode: (payload: {
    email: string;
    purpose: 'register' | 'reset_password';
    turnstile_token?: string;
  }) =>
    apiRequest<{ ok: boolean }>('/auth/send-code', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  forgotPassword: (payload: { email: string; turnstile_token?: string }) =>
    apiRequest<{ ok: boolean }>('/auth/forgot-password', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  resetPassword: (payload: { email: string; code: string; new_password: string }) =>
    apiRequest<{ ok: boolean }>('/auth/reset-password', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  verifyStepUp: (payload: { password?: string; totp_code?: string }) =>
    apiRequest<{ token: string; expires_in: number }>('/auth/step-up', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // User Billing
  billingSummary: () => apiRequest<BillingSummaryResponse>('/billing/summary'),
  listPlans: () => apiRequest<{ plans: Plan[] }>('/billing/plans'),
  listPackages: () => apiRequest<{ packages: CreditPackage[] }>('/billing/packages'),
  listLedger: (limit = 50, offset = 0) =>
    apiRequest<{ entries: CreditLedgerEntry[] }>(`/billing/ledger?limit=${limit}&offset=${offset}`),
  createOrder: (payload: {
    provider: string;
    channel: string;
    product_type: 'credits_pack' | 'plan_monthly' | 'plan_yearly';
    product_id: string;
  }) =>
    apiRequest<{ order: PaymentOrder }>('/billing/orders', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  getOrder: (orderNo: string) =>
    apiRequest<{ order: PaymentOrder }>(`/billing/orders/${encodeURIComponent(orderNo)}`),
  listOrders: (limit = 20, offset = 0) =>
    apiRequest<{ orders: PaymentOrder[] }>(`/billing/orders?limit=${limit}&offset=${offset}`),
  getOrderReceiptUrl: (orderNo: string) =>
    `/api/v1/billing/orders/${encodeURIComponent(orderNo)}/receipt`,
  previewPlanChange: (payload: {
    target_plan_id: string;
    billing_cycle: 'monthly' | 'yearly';
    currency?: 'CNY' | 'USD' | string;
  }) =>
    apiRequest<{ preview: PlanChangePreview }>('/billing/plan/preview', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  scheduleDowngrade: (target_plan_id: string) =>
    apiRequest<{ subscription: UserSubscription }>('/billing/plan/downgrade', {
      method: 'POST',
      body: JSON.stringify({ target_plan_id }),
    }),
  cancelScheduledDowngrade: () =>
    apiRequest<{ subscription: UserSubscription }>('/billing/plan/downgrade', {
      method: 'DELETE',
    }),
  createStripeCheckout: (payload: {
    product_type: 'credits_pack' | 'plan_monthly' | 'plan_yearly';
    product_id: string;
    success_url?: string;
    cancel_url?: string;
  }) =>
    apiRequest<StripeSessionResult>('/billing/stripe/checkout', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  createStripePortal: (return_url?: string) =>
    apiRequest<StripeSessionResult>('/billing/stripe/portal', {
      method: 'POST',
      body: JSON.stringify({ return_url }),
    }),
  redeemCode: (code: string) =>
    apiRequest<{ result: RedeemResult }>('/billing/redeem', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),

  // User Personal AI (BYOK) & Personal Privacy
  getMyAIConfig: () =>
    apiRequest<{ config: UserAIConfig; site_models: AIModelPricing[] }>('/ai/my-config'),
  saveMyAIConfig: (payload: {
    mode: 'site' | 'byok';
    site_chat_model?: string;
    byok_base_url?: string;
    byok_api_key?: string;
    byok_chat_model?: string;
    byok_classify_model?: string;
    byok_user_agent?: string;
    writing_style_enabled?: boolean;
    writing_style_profile?: string;
    auto_predraft_enabled?: boolean;
    digest_enabled?: boolean;
  }) =>
    apiRequest<{ config: UserAIConfig }>('/ai/my-config', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  listAIDigests: (limit?: number) =>
    apiRequest<{ digests: DigestRecord[]; digest_enabled: boolean }>(
      limit ? `/ai/digests?limit=${limit}` : '/ai/digests',
    ),
  generateAIDigest: () =>
    apiRequest<{ digest: DigestRecord }>('/ai/digests/generate', {
      method: 'POST',
    }),
  archiveDigestLowPriority: (id: string) =>
    apiRequest<{ ok: boolean; archived_threads: number }>(
      `/ai/digests/${encodeURIComponent(id)}/archive-low-priority`,
      { method: 'POST' },
    ),
  learnMyWritingStyle: () =>
    apiRequest<LearnWritingStyleResult>('/ai/my-style/learn', {
      method: 'POST',
    }),
  generateMailRule: (prompt: string) =>
    apiRequest<{ rule: MailRuleInput }>('/ai/rules/generate', {
      method: 'POST',
      body: JSON.stringify({ prompt }),
    }),
  probeMyBYOKModels: (payload: { base_url?: string; api_key?: string; user_agent?: string }) =>
    apiRequest<ProbeModelsResult>('/ai/my-config/probe', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  getMyPrivacyConfig: () => apiRequest<{ config: UserPrivacyOverlay }>('/privacy/my-config'),
  listPublicCatalogPlans: () => apiRequest<{ plans: Plan[] }>('/public/plans'),
  saveMyPrivacyConfig: (config: UserPrivacyOverlay) =>
    apiRequest<{ config: UserPrivacyOverlay }>('/privacy/my-config', {
      method: 'PUT',
      body: JSON.stringify(config),
    }),
  testMyPrivacyFilter: (payload: {
    text: string;
    overlay?: UserPrivacyOverlay;
    high_risk_only?: boolean;
  }) =>
    apiRequest<PrivacyTryItResult>('/privacy/test', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // Admin Console APIs
  adminOverview: (days = 14) => apiRequest<AdminOverview>(`/admin/overview?days=${days}`),
  adminStorageStats: () => apiRequest<AdminStorageStatsResponse>('/admin/infra/storage'),
  adminTriggerGC: () => apiRequest<{ ok: boolean }>('/admin/infra/gc', { method: 'POST' }),
  adminGetSitePolicy: () => apiRequest<{ policy: SitePolicy }>('/admin/site-policy'),
  adminSaveSitePolicy: (payload: SitePolicyUpdatePayload) =>
    apiRequest<{ policy: SitePolicy }>('/admin/site-policy', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  adminListPlans: () => apiRequest<{ plans: Plan[] }>('/admin/plans'),
  adminUpsertPlan: (plan: Partial<Plan>) =>
    apiRequest<{ plan: Plan }>('/admin/plans', { method: 'PUT', body: JSON.stringify(plan) }),
  adminListPackages: () => apiRequest<{ packages: CreditPackage[] }>('/admin/packages'),
  adminUpsertPackage: (pkg: Partial<CreditPackage>) =>
    apiRequest<{ package: CreditPackage }>('/admin/packages', { method: 'PUT', body: JSON.stringify(pkg) }),
  adminListModelPricing: () => apiRequest<{ models: AIModelPricing[] }>('/admin/ai/pricing'),
  adminUpsertModelPricing: (model: AIModelPricing) =>
    apiRequest<{ model: AIModelPricing }>('/admin/ai/pricing', { method: 'PUT', body: JSON.stringify(model) }),
  adminDeleteModelPricing: (modelId: string) =>
    apiRequest<{ ok: boolean }>(`/admin/ai/pricing/${encodeURIComponent(modelId)}`, {
      method: 'DELETE',
    }),
  adminListOrders: (
    statusOrParams:
      | string
      | {
          status?: string;
          provider?: string;
          q?: string;
          limit?: number;
          offset?: number;
        } = 'all',
    limit = 50,
    offset = 0,
    q = '',
  ) => {
    const sp = new URLSearchParams();
    if (typeof statusOrParams === 'object' && statusOrParams !== null) {
      sp.set('status', statusOrParams.status || 'all');
      if (statusOrParams.provider?.trim() && statusOrParams.provider !== 'all') {
        sp.set('provider', statusOrParams.provider.trim());
      }
      if (statusOrParams.q?.trim()) sp.set('q', statusOrParams.q.trim());
      sp.set('limit', String(statusOrParams.limit ?? 50));
      if (statusOrParams.offset !== undefined) sp.set('offset', String(statusOrParams.offset));
    } else {
      sp.set('status', statusOrParams || 'all');
      if (q.trim()) sp.set('q', q.trim());
      sp.set('limit', String(limit));
      if (offset > 0) sp.set('offset', String(offset));
    }
    return apiRequest<{
      orders: PaymentOrder[];
      total?: number;
      limit?: number;
      offset?: number;
    }>(`/admin/orders?${sp.toString()}`);
  },
  adminFulfillOrder: (orderNo: string, providerTradeNo = '') =>
    apiRequest<{ ok: boolean }>(`/admin/orders/${encodeURIComponent(orderNo)}/fulfill`, {
      method: 'POST',
      body: JSON.stringify({ provider_trade_no: providerTradeNo }),
    }),
  adminRefundOrder: (orderNo: string, reason: string, force?: boolean) =>
    apiRequest<{ order: PaymentOrder }>(`/admin/orders/${encodeURIComponent(orderNo)}/refund`, {
      method: 'POST',
      body: JSON.stringify(force !== undefined ? { reason, force } : { reason }),
    }),
  adminGetPaymentConfig: () => apiRequest<{ config: PaymentGatewayConfig }>('/admin/payments/config'),
  adminSavePaymentConfig: (config: PaymentGatewayConfig) =>
    apiRequest<{ config: PaymentGatewayConfig }>('/admin/payments/config', {
      method: 'PUT',
      body: JSON.stringify(config),
    }),
  adminListRedeemCodes: (
    limitOrParams:
      | number
      | {
          q?: string;
          batch_label?: string;
          status?: string;
          reward_type?: string;
          limit?: number;
          offset?: number;
        } = 50,
  ) => {
    const sp = new URLSearchParams();
    if (typeof limitOrParams === 'object' && limitOrParams !== null) {
      if (limitOrParams.q?.trim()) sp.set('q', limitOrParams.q.trim());
      if (limitOrParams.batch_label?.trim()) sp.set('batch_label', limitOrParams.batch_label.trim());
      if (limitOrParams.status?.trim() && limitOrParams.status !== 'all') {
        sp.set('status', limitOrParams.status.trim());
      }
      if (limitOrParams.reward_type?.trim() && limitOrParams.reward_type !== 'all') {
        sp.set('reward_type', limitOrParams.reward_type.trim());
      }
      sp.set('limit', String(limitOrParams.limit ?? 50));
      if (limitOrParams.offset !== undefined) sp.set('offset', String(limitOrParams.offset));
    } else {
      sp.set('limit', String(limitOrParams));
    }
    return apiRequest<{
      codes: RedeemCodeRecord[];
      total?: number;
      limit?: number;
      offset?: number;
    }>(`/admin/redeem-codes?${sp.toString()}`);
  },
  adminGenerateRedeemCodes: (payload: {
    count: number;
    batch_label?: string;
    reward_type: 'credits' | 'plan_days';
    credits_amount?: number;
    plan_id?: string;
    plan_days?: number;
    max_uses?: number;
    expires_in_hours?: number;
  }) =>
    apiRequest<{ codes: Array<{ id: string; code: string; code_hint: string; batch_label?: string }> }>(
      '/admin/redeem-codes',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    ),
  adminListRedeemCodeUsages: (id: string) =>
    apiRequest<{ usages: RedeemCodeUsageRecord[] }>(
      `/admin/redeem-codes/${encodeURIComponent(id)}/usages`,
    ),
  adminRevokeRedeemCode: (id: string) =>
    apiRequest<{ ok: boolean }>(`/admin/redeem-codes/${id}`, { method: 'DELETE' }),
  adminAdjustUserCredits: (
    userId: string,
    payload: { delta_credits: number; pool: 'paid' | 'bonus'; reason: string; expires_days?: number },
  ) =>
    apiRequest<{ balance_after: number }>(`/admin/users/${userId}/credits`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  adminSetUserPlan: (userId: string, payload: { plan_id: string; duration_days: number }) =>
    apiRequest<{ ok: boolean }>(`/admin/users/${userId}/plan`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  adminGetUserLedger: (userId: string, limit = 50, offset = 0) =>
    apiRequest<{ entries: CreditLedgerEntry[] }>(
      `/admin/users/${userId}/ledger?limit=${limit}&offset=${offset}`,
    ),
  adminCreateUser: (payload: {
    email: string;
    display_name: string;
    password: string;
    role: 'admin' | 'member' | string;
    email_verified: boolean;
  }) =>
    apiRequest<{ user: User }>('/admin/users', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  adminDeleteUser: (userId: string) =>
    apiRequest<{ ok: boolean }>(`/admin/users/${encodeURIComponent(userId)}`, {
      method: 'DELETE',
    }),
  adminVerifyUserEmail: (userId: string, verified: boolean) =>
    apiRequest<{ ok: boolean }>(`/admin/users/${encodeURIComponent(userId)}/verify-email`, {
      method: 'POST',
      body: JSON.stringify({ verified }),
    }),
  adminRevokeUserSession: (userId: string, hash: string) =>
    apiRequest<{ ok: boolean }>(
      `/admin/users/${encodeURIComponent(userId)}/sessions/${encodeURIComponent(hash)}`,
      { method: 'DELETE' },
    ),
  adminListUserMailAccounts: (userId: string) =>
    apiRequest<{ accounts: MailAccount[] }>(
      `/admin/users/${encodeURIComponent(userId)}/mail-accounts`,
    ),
  adminSyncUserMailAccount: (userId: string, accId: string) =>
    apiRequest<{ ok?: boolean; queued?: boolean }>(
      `/admin/users/${encodeURIComponent(userId)}/mail-accounts/${encodeURIComponent(accId)}/sync`,
      { method: 'POST' },
    ),
};
