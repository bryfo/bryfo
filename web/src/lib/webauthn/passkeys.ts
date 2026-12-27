import 'webauthn-polyfills';
import { ApiError, apiRequest, setStepUpToken } from '@/lib/api/client';
import type { User } from '@/lib/api/types';
import { translateErrorCode } from '@/shared/i18n';

export interface PasskeyRecord {
  id: string;
  credential_id: string;
  name: string;
  aaguid: string;
  provider_name: string;
  transports: string[];
  backup_eligible: boolean;
  backup_state: boolean;
  clone_warning: boolean;
  last_used_at?: string | null;
  created_at: string;
}

export interface PasskeyListResponse {
  rp_id: string;
  passkey_user_id: string;
  passkeys: PasskeyRecord[];
}

export interface PasskeyCapabilities {
  supported: boolean;
  platformAuthenticator: boolean;
  conditionalGet: boolean;
}

interface WebAuthnPublicKeyCredentialStatic {
  getClientCapabilities?: () => Promise<Record<string, boolean | undefined>>;
  parseCreationOptionsFromJSON?: (options: Record<string, unknown>) => PublicKeyCredentialCreationOptions;
  parseRequestOptionsFromJSON?: (options: Record<string, unknown>) => PublicKeyCredentialRequestOptions;
  signalUnknownCredential?: (opts: { rpId: string; credentialId: string }) => Promise<void>;
  signalAllAcceptedCredentials?: (opts: {
    rpId: string;
    userId: string;
    allAcceptedCredentialIds: string[];
  }) => Promise<void>;
  signalCurrentUserDetails?: (opts: {
    rpId: string;
    userId: string;
    name: string;
    displayName: string;
  }) => Promise<void>;
}

interface SerializablePublicKeyCredential extends Credential {
  id: string;
  toJSON?: () => Record<string, unknown>;
}

function getPKC(): WebAuthnPublicKeyCredentialStatic | null {
  if (typeof window === 'undefined' || !('PublicKeyCredential' in window)) {
    return null;
  }
  return window.PublicKeyCredential as unknown as WebAuthnPublicKeyCredentialStatic;
}

/**
 * Validates strict unpadded Base64URL encoding required by WebAuthn Signal APIs.
 */
export function isValidBase64Url(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    value.length > 0 &&
    value.length % 4 !== 1 &&
    /^[A-Za-z0-9_-]+$/.test(value)
  );
}

export async function getPasskeyCapabilities(): Promise<PasskeyCapabilities> {
  const pkc = getPKC();
  if (!pkc || typeof navigator === 'undefined' || !navigator.credentials) {
    return { supported: false, platformAuthenticator: false, conditionalGet: false };
  }
  try {
    if (typeof pkc.getClientCapabilities === 'function') {
      const caps = await pkc.getClientCapabilities();
      return {
        supported: true,
        platformAuthenticator: Boolean(caps.passkeyPlatformAuthenticator),
        conditionalGet: Boolean(caps.conditionalGet),
      };
    }
    return { supported: true, platformAuthenticator: true, conditionalGet: false };
  } catch {
    return { supported: false, platformAuthenticator: false, conditionalGet: false };
  }
}

export async function signalUnknownCredential(rpId: string | undefined, credentialId: string | undefined): Promise<void> {
  const pkc = getPKC();
  if (!pkc?.signalUnknownCredential) return;
  if (!rpId || !isValidBase64Url(credentialId)) return;
  try {
    await pkc.signalUnknownCredential({ rpId, credentialId });
  } catch (err) {
    console.warn('WebAuthn signalUnknownCredential warning:', err);
  }
}

export async function signalAllAcceptedCredentials(
  rpId: string | undefined,
  userId: string | undefined,
  credentialIds: string[],
): Promise<void> {
  const pkc = getPKC();
  if (!pkc?.signalAllAcceptedCredentials) return;
  if (!rpId || !isValidBase64Url(userId) || !credentialIds.every(isValidBase64Url)) {
    return;
  }
  try {
    await pkc.signalAllAcceptedCredentials({
      rpId,
      userId,
      allAcceptedCredentialIds: credentialIds,
    });
  } catch (err) {
    console.warn('WebAuthn signalAllAcceptedCredentials warning:', err);
  }
}

export async function signalCurrentUserDetails(
  rpId: string | undefined,
  userId: string | undefined,
  name: string,
  displayName: string,
): Promise<void> {
  const pkc = getPKC();
  if (!pkc?.signalCurrentUserDetails) return;
  if (!rpId || !isValidBase64Url(userId) || !name.trim()) return;
  try {
    await pkc.signalCurrentUserDetails({
      rpId,
      userId,
      name: name.trim(),
      displayName: displayName.trim() || name.trim(),
    });
  } catch (err) {
    console.warn('WebAuthn signalCurrentUserDetails warning:', err);
  }
}

export function listPasskeys(): Promise<PasskeyListResponse> {
  return apiRequest<PasskeyListResponse>('/auth/passkeys');
}

export function renamePasskey(id: string, name: string): Promise<{ passkey: PasskeyRecord }> {
  return apiRequest<{ passkey: PasskeyRecord }>(`/auth/passkeys/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify({ name }),
  });
}

export async function deletePasskey(id: string): Promise<PasskeyListResponse | null> {
  const res = await apiRequest<{
    ok: boolean;
    rp_id?: string;
    passkey_user_id?: string;
    passkeys?: PasskeyRecord[];
  }>(`/auth/passkeys/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  });
  if (res.rp_id && res.passkey_user_id && Array.isArray(res.passkeys)) {
    void signalAllAcceptedCredentials(
      res.rp_id,
      res.passkey_user_id,
      res.passkeys.map((p) => p.credential_id),
    );
    return {
      rp_id: res.rp_id,
      passkey_user_id: res.passkey_user_id,
      passkeys: res.passkeys,
    };
  }
  return null;
}

export function isPasskeyAbortOrCancel(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  const name = 'name' in err ? String((err as { name?: unknown }).name) : '';
  return name === 'NotAllowedError' || name === 'AbortError';
}

function createWebAuthnError(code: 'WEBAUTHN_NOT_SUPPORTED' | 'WEBAUTHN_SERIALIZE_FAILED', fallback: string): ApiError {
  return new ApiError(400, translateErrorCode(code, fallback), code);
}

export async function registerPasskey(name?: string, promotion = false): Promise<PasskeyRecord | null> {
  const pkc = getPKC();
  if (!pkc?.parseCreationOptionsFromJSON || !navigator.credentials?.create) {
    throw createWebAuthnError('WEBAUTHN_NOT_SUPPORTED', 'Passkeys are not supported in this browser');
  }

  const begin = await apiRequest<{
    challenge_id: string;
    options: Record<string, unknown>;
  }>('/auth/passkeys/register/begin', {
    method: 'POST',
    body: JSON.stringify({ promotion }),
  });

  const publicKey = pkc.parseCreationOptionsFromJSON(begin.options);
  const serverRpId = publicKey.rp?.id;

  let credential: SerializablePublicKeyCredential | null = null;
  try {
    credential = (await navigator.credentials.create({
      publicKey,
    })) as SerializablePublicKeyCredential | null;
  } catch (err) {
    if (isPasskeyAbortOrCancel(err)) {
      return null;
    }
    throw err;
  }
  if (!credential) return null;

  const encoded = typeof credential.toJSON === 'function' ? credential.toJSON() : null;
  if (!encoded) {
    throw createWebAuthnError('WEBAUTHN_SERIALIZE_FAILED', 'Browser failed to serialize passkey attestation');
  }
  const encodedId = typeof encoded.id === 'string' ? encoded.id : credential.id;

  try {
    const fin = await apiRequest<{ passkey: PasskeyRecord }>('/auth/passkeys/register/finish', {
      method: 'POST',
      body: JSON.stringify({
        challenge_id: begin.challenge_id,
        name: name?.trim() || undefined,
        credential: encoded,
      }),
    });
    return fin.passkey;
  } catch (serverErr) {
    // Segregated verification failure: signal password manager to clean up orphaned credential.
    await signalUnknownCredential(serverRpId, encodedId);
    throw serverErr;
  }
}

export async function loginWithPasskey(opts?: {
  conditional?: boolean;
  signal?: AbortSignal;
}): Promise<User | null> {
  const pkc = getPKC();
  if (!pkc?.parseRequestOptionsFromJSON || !navigator.credentials?.get) {
    if (opts?.conditional) return null;
    throw createWebAuthnError('WEBAUTHN_NOT_SUPPORTED', 'Passkeys are not supported in this browser');
  }

  const begin = await apiRequest<{
    challenge_id: string;
    options: Record<string, unknown>;
  }>('/auth/passkeys/login/begin', {
    method: 'POST',
  });

  const publicKey = pkc.parseRequestOptionsFromJSON(begin.options);
  const serverRpId = publicKey.rpId;

  let credential: SerializablePublicKeyCredential | null = null;
  try {
    credential = (await navigator.credentials.get({
      publicKey,
      signal: opts?.signal,
      ...(opts?.conditional ? { mediation: 'conditional' as CredentialMediationRequirement } : {}),
    })) as SerializablePublicKeyCredential | null;
  } catch (err) {
    if (isPasskeyAbortOrCancel(err)) {
      return null;
    }
    throw err;
  }
  if (!credential) return null;

  const encoded = typeof credential.toJSON === 'function' ? credential.toJSON() : null;
  if (!encoded) {
    throw createWebAuthnError('WEBAUTHN_SERIALIZE_FAILED', 'Browser failed to serialize passkey assertion');
  }
  const encodedId = typeof encoded.id === 'string' ? encoded.id : credential.id;

  try {
    const fin = await apiRequest<{ user: User }>('/auth/passkeys/login/finish', {
      method: 'POST',
      body: JSON.stringify({
        challenge_id: begin.challenge_id,
        credential: encoded,
      }),
    });
    return fin.user;
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      await signalUnknownCredential(serverRpId, encodedId);
    }
    throw err;
  }
}

export async function verifyStepUpWithPasskey(signal?: AbortSignal): Promise<boolean> {
  const pkc = getPKC();
  if (!pkc?.parseRequestOptionsFromJSON || !navigator.credentials?.get) {
    throw createWebAuthnError('WEBAUTHN_NOT_SUPPORTED', 'Passkeys are not supported in this browser');
  }

  const begin = await apiRequest<{
    challenge_id: string;
    options: Record<string, unknown>;
  }>('/auth/passkeys/step-up/begin', {
    method: 'POST',
  });

  const publicKey = pkc.parseRequestOptionsFromJSON(begin.options);
  const serverRpId = publicKey.rpId;

  let credential: SerializablePublicKeyCredential | null = null;
  try {
    credential = (await navigator.credentials.get({
      publicKey,
      signal,
    })) as SerializablePublicKeyCredential | null;
  } catch (err) {
    if (isPasskeyAbortOrCancel(err)) {
      return false;
    }
    throw err;
  }
  if (!credential) return false;

  const encoded = typeof credential.toJSON === 'function' ? credential.toJSON() : null;
  if (!encoded) {
    throw createWebAuthnError('WEBAUTHN_SERIALIZE_FAILED', 'Browser failed to serialize passkey assertion');
  }
  const encodedId = typeof encoded.id === 'string' ? encoded.id : credential.id;

  try {
    const fin = await apiRequest<{ token: string; expires_in: number }>('/auth/passkeys/step-up/finish', {
      method: 'POST',
      body: JSON.stringify({
        challenge_id: begin.challenge_id,
        credential: encoded,
      }),
    });
    setStepUpToken(fin.token, fin.expires_in);
    return true;
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      await signalUnknownCredential(serverRpId, encodedId);
    }
    throw err;
  }
}
