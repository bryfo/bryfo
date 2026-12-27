import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  isValidBase64Url,
  loginWithPasskey,
  signalAllAcceptedCredentials,
  signalCurrentUserDetails,
  verifyStepUpWithPasskey,
} from '@/lib/webauthn/passkeys';
import { clearStepUpToken, getStepUpToken } from '@/lib/api/client';

describe('WebAuthn Passkeys client module', () => {
  const originalPKC = (window as unknown as { PublicKeyCredential?: unknown }).PublicKeyCredential;
  const originalCredentials = navigator.credentials;
  const originalFetch = globalThis.fetch;

  afterEach(() => {
    (window as unknown as { PublicKeyCredential?: unknown }).PublicKeyCredential = originalPKC;
    Object.defineProperty(navigator, 'credentials', {
      value: originalCredentials,
      configurable: true,
    });
    globalThis.fetch = originalFetch;
    clearStepUpToken();
    vi.restoreAllMocks();
  });

  it('validates strict unpadded Base64URL strings for Signal API safety', () => {
    expect(isValidBase64Url('dGVzdC1jcmVkLTE')).toBe(true);
    expect(isValidBase64Url('AbCd_0123-xyzA')).toBe(true);
    expect(isValidBase64Url('AbCd_0123-xyz')).toBe(false); // length 13 (% 4 === 1) rejected
    expect(isValidBase64Url('passkey-1=')).toBe(false); // padding rejected
    expect(isValidBase64Url('bad:id')).toBe(false);
    expect(isValidBase64Url('a')).toBe(false); // length % 4 === 1 rejected
    expect(isValidBase64Url('')).toBe(false);
  });

  it('invokes signalAllAcceptedCredentials and signalCurrentUserDetails with server rpId and skips invalid IDs', async () => {
    const signalAll = vi.fn().mockResolvedValue(undefined);
    const signalUser = vi.fn().mockResolvedValue(undefined);
    (window as unknown as { PublicKeyCredential: unknown }).PublicKeyCredential = {
      signalAllAcceptedCredentials: signalAll,
      signalCurrentUserDetails: signalUser,
    };

    await signalAllAcceptedCredentials('mail.bryfo.example', 'dXNlci0xMjM0NTY3OA', ['dGVzdC1jcmVkLTE']);
    expect(signalAll).toHaveBeenCalledWith({
      rpId: 'mail.bryfo.example',
      userId: 'dXNlci0xMjM0NTY3OA',
      allAcceptedCredentialIds: ['dGVzdC1jcmVkLTE'],
    });

    // Malformed IDs must be safely skipped without throwing
    signalAll.mockClear();
    await signalAllAcceptedCredentials('mail.bryfo.example', 'bad=user', ['dGVzdC1jcmVkLTE']);
    expect(signalAll).not.toHaveBeenCalled();

    await signalCurrentUserDetails('mail.bryfo.example', 'dXNlci0xMjM0NTY3OA', 'alice@bryfo.example', 'Alice');
    expect(signalUser).toHaveBeenCalledWith({
      rpId: 'mail.bryfo.example',
      userId: 'dXNlci0xMjM0NTY3OA',
      name: 'alice@bryfo.example',
      displayName: 'Alice',
    });
  });

  it('signals unknown credential on HTTP 404 during loginWithPasskey using server rpId', async () => {
    const signalUnknown = vi.fn().mockResolvedValue(undefined);
    (window as unknown as { PublicKeyCredential: unknown }).PublicKeyCredential = {
      parseRequestOptionsFromJSON: (opts: Record<string, unknown>) => opts,
      signalUnknownCredential: signalUnknown,
    };
    Object.defineProperty(navigator, 'credentials', {
      value: {
        get: vi.fn().mockResolvedValue({
          id: 'dGVzdC1jcmVkLTE',
          toJSON: () => ({ id: 'dGVzdC1jcmVkLTE', rawId: 'dGVzdC1jcmVkLTE', type: 'public-key' }),
        }),
      },
      configurable: true,
    });

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/auth/passkeys/login/begin')) {
        return new Response(
          JSON.stringify({
            challenge_id: 'chal-1',
            options: { challenge: 'Y2hhbGxlbmdl', rpId: 'bryfo.example', allowCredentials: [] },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({ code: 'PASSKEY_NOT_FOUND', error: 'passkey credential not found' }),
        { status: 404, headers: { 'Content-Type': 'application/json' } },
      );
    }) as unknown as typeof fetch;

    await expect(loginWithPasskey()).rejects.toThrow();
    expect(signalUnknown).toHaveBeenCalledWith({
      rpId: 'bryfo.example',
      credentialId: 'dGVzdC1jcmVkLTE',
    });
  });

  it('stores Step-Up token after verifyStepUpWithPasskey succeeds', async () => {
    (window as unknown as { PublicKeyCredential: unknown }).PublicKeyCredential = {
      parseRequestOptionsFromJSON: (opts: Record<string, unknown>) => opts,
    };
    Object.defineProperty(navigator, 'credentials', {
      value: {
        get: vi.fn().mockResolvedValue({
          id: 'dGVzdC1jcmVkLTE',
          toJSON: () => ({ id: 'dGVzdC1jcmVkLTE', rawId: 'dGVzdC1jcmVkLTE', type: 'public-key' }),
        }),
      },
      configurable: true,
    });

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/auth/passkeys/step-up/begin')) {
        return new Response(
          JSON.stringify({
            challenge_id: 'step-chal-1',
            options: {
              challenge: 'Y2hhbGxlbmdl',
              rpId: 'bryfo.example',
              allowCredentials: [{ type: 'public-key', id: 'dGVzdC1jcmVkLTE' }],
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({ token: 'step-tok-passkey-123', expires_in: 600 }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    }) as unknown as typeof fetch;

    const ok = await verifyStepUpWithPasskey();
    expect(ok).toBe(true);
    expect(getStepUpToken()).toBe('step-tok-passkey-123');
  });
});
