import { toast } from '@heroui/react';
import { ApiError } from './client';

export type ErrorSeverity = 'danger' | 'warning' | 'accent';

const WARNING_ERROR_CODES = new Set([
  'RATE_LIMITED',
  'TOTP_REPLAYED',
  'OIDC_TOTP_CHALLENGE_INVALID',
  'INSUFFICIENT_CREDITS',
  'STORAGE_QUOTA_EXCEEDED',
  'ACCOUNT_QUOTA_EXCEEDED',
  'BYOK_NOT_ALLOWED',
  'MCP_NOT_ALLOWED',
  'PERSONAL_PRIVACY_NOT_ALLOWED',
  'BACKFILL_QUOTA_EXCEEDED',
  'RECIPIENT_LIMIT_EXCEEDED',
  'DAILY_SEND_LIMIT_EXCEEDED',
  'ATTACHMENT_TOO_LARGE',
  'MODEL_NOT_ALLOWED',
  'PLAN_UPGRADE_REQUIRED',
  'API_KEY_REQUIRED',
  'API_KEY_REQUIRED_ON_ORIGIN_CHANGE',
  'DEFAULT_PRICING_PROTECTED',
  'REFUND_INSUFFICIENT_CREDITS',
  'PRORATION_STATE_CHANGED',
  'EMERGENCY_READ_ONLY',
  'OUTBOUND_SMTP_PAUSED',
  'MCP_DISABLED',
  'AI_DISABLED',
  'REGISTRATION_PAUSED',
  'SMTP_REQUIRED',
  'SMTP_NOT_CONFIGURED',
  'CONFIRMATION_REQUIRED',
  'DRAFT_ALREADY_SENDING',
  'REINDEX_ALREADY_RUNNING',
  'GRACE_PERIOD_READ_ONLY',
  'EMAIL_NOT_VERIFIED',
  'TURNSTILE_FAILED',
  'REDEEM_INVALID',
  'REDEEM_ALREADY_USED',
  'INVALID_INVITE',
  'EMAIL_EXISTS',
  'BAD_REQUEST',
  'CONFLICT',
  'VALIDATION_ERROR',
  'INVALID_LOCALPART',
  'MANAGED_MAILBOX_RESERVED',
  'MAILSERVER_CREDENTIAL_REQUIRED',
  'PLAN_REQUIRED',
  'EXTERNAL_CLIENT_NOT_ALLOWED',
  'MANAGED_MAILBOX_SEND_DISABLED',
  'MANAGED_MAILBOX_RELEASE_REQUIRED',
  'MANAGED_ACCOUNT_CONFLICT',
  'MANAGED_ACCOUNT_FIELD_READ_ONLY',
  'MANAGED_MAILBOX_STATE_CONFLICT',
  'MANAGED_MAILBOX_LIMIT_REACHED',
  'ADDRESS_UNAVAILABLE',
  'DOMAIN_UNAVAILABLE',
  'DOMAIN_NOT_VERIFIED',
  'DOMAIN_IN_USE',
  'MAILSERVER_PROVIDER_IN_USE',
  'IDEMPOTENCY_CONFLICT',
  'MAILSERVER_DISABLED',
  'SOLE_ADMIN_CANNOT_DELETE',
  'STORAGE_BUCKET_IN_USE',
  'REGISTRATION_CLOSED',
  'UPSTREAM_TIMEOUT',
  'CONTEXT_CANCELED',
  'INSUFFICIENT_SENT_SAMPLES',
  'INVALID_GENERATED_RULE',
  'INVALID_MIGRATION_PASSPHRASE',
  'INVALID_MIGRATION_ARCHIVE',
  'INVALID_PASSKEY_NAME',
  'NO_PASSKEYS',
  'LOCAL_SINGLE_USER',
  'PASSKEY_LAST_FACTOR',
  'PASSKEY_ALREADY_EXISTS',
]);

const ACCENT_ERROR_CODES = new Set([
  'UNAUTHORIZED',
  'STEP_UP_REQUIRED',
  'STEP_UP_REAUTH_REQUIRED',
  'TOTP_REQUIRED',
  'OIDC_LINK_REQUIRES_LOGIN',
  'BILLING_DISABLED',
]);

/**
 * 按错误语义分级决定展示颜色/图标：
 * - danger（红）：凭据错误、账号禁用、权限拒绝、SSRF 拦截、支付/服务端异常
 * - warning（琥珀黄）：限流、点数/配额不足、验证码重放/过期、人机验证、参数校验与冲突
 * - accent（主题蓝）：登录态过期、二次身份验证提醒、自托管功能提示
 */
export function getErrorSeverity(err: unknown): ErrorSeverity {
  if (err instanceof ApiError) {
    if (err.code) {
      if (WARNING_ERROR_CODES.has(err.code)) return 'warning';
      if (ACCENT_ERROR_CODES.has(err.code)) return 'accent';
      return 'danger';
    }
    if (err.status === 400 || err.status === 402 || err.status === 409 || err.status === 429) {
      return 'warning';
    }
    if (err.status === 401) return 'accent';
    return 'danger';
  }
  return 'danger';
}

export function showErrorToast(err: unknown, fallbackMessage?: string) {
  const msg = err instanceof Error && err.message ? err.message : fallbackMessage || 'Request failed';
  const severity = getErrorSeverity(err);
  if (severity === 'warning') {
    toast.warning(msg);
  } else if (severity === 'accent') {
    toast.info(msg);
  } else {
    toast.danger(msg);
  }
}
