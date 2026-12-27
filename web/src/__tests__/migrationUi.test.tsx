import { useState, type ReactNode } from 'react';
import { MemoryRouter } from 'react-router';
import { I18nextProvider } from 'react-i18next';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { domMax, LazyMotion, MotionGlobalConfig } from 'motion/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MigrationRestoreCard } from '@/components/settings/MigrationRestoreCard';
import type { MigrationRestoreSummary } from '@/lib/api/types';
import { ThemeProvider } from '@/lib/theme';
import { i18n, setLanguagePreference } from '@/shared/i18n';
import commonEn from '@/shared/i18n/locales/en/common.json';
import commonZh from '@/shared/i18n/locales/zh-CN/common.json';

MotionGlobalConfig.skipAnimations = true;

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false },
    },
  });
}

function TestProviders({ children }: { children: ReactNode }) {
  const [qc] = useState(createTestQueryClient);
  return (
    <MemoryRouter initialEntries={['/account']}>
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={qc}>
          <ThemeProvider>
            <LazyMotion features={domMax}>{children}</LazyMotion>
          </ThemeProvider>
        </QueryClientProvider>
      </I18nextProvider>
    </MemoryRouter>
  );
}

function renderCard(onError?: (msg: string | null) => void) {
  return render(
    <TestProviders>
      <MigrationRestoreCard onError={onError} />
    </TestProviders>,
  );
}

const sampleSummary: MigrationRestoreSummary = {
  scope: 'full',
  accounts_created: 2,
  accounts_updated: 1,
  accounts_credentials_restored: 2,
  auth_required_accounts: ['needs-auth@example.com'],
  labels_restored: 5,
  rules_restored: 3,
  templates_restored: 4,
  contacts_restored: 12,
  trusted_senders_restored: 2,
  screener_senders_restored: 1,
  unsubscribed_restored: 0,
  notes_restored: 6,
  privacy_restored: true,
  ai_config_restored: true,
  ai_key_restored: true,
  alias_key_restored: false,
  has_credentials_vault: true,
  credentials_unlocked: true,
  messages_imported: 42,
  messages_skipped: 7,
  messages_failed: 0,
};

describe('MigrationRestoreCard', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(async () => {
    await setLanguagePreference('en');
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    localStorage.clear();
    vi.unstubAllGlobals();
  });

  it('renders file picker, restore options, optional passphrase field, and disables submit until a file is chosen', () => {
    renderCard();

    expect(screen.getByText('Restore from Bryfo Migration Bundle')).toBeTruthy();
    expect(screen.getByLabelText('Migration Archive (.zip / .json)')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Choose file' })).toBeTruthy();
    expect(screen.getByText('No file selected')).toBeTruthy();

    const configCheckbox = screen.getByRole('checkbox', {
      name: /Restore configuration/i,
    }) as HTMLInputElement;
    const mailCheckbox = screen.getByRole('checkbox', {
      name: /Restore offline messages/i,
    }) as HTMLInputElement;
    expect(configCheckbox.checked).toBe(true);
    expect(mailCheckbox.checked).toBe(true);

    expect(screen.getByLabelText('Migration Decryption Passphrase (optional)')).toBeTruthy();

    const restoreBtn = screen.getByRole('button', { name: 'Restore Migration Bundle' });
    expect((restoreBtn as HTMLButtonElement).disabled).toBe(true);
  });

  it('uploads a mock .zip with FormData and renders summary counts and auth_required_accounts warning', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ result: sampleSummary }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    const onError = vi.fn();
    renderCard(onError);

    const fileInput = screen.getByLabelText('Migration Archive (.zip / .json)') as HTMLInputElement;
    const mockZip = new File([new Uint8Array([80, 75, 3, 4])], 'bryfo-backup.zip', {
      type: 'application/zip',
    });
    fireEvent.change(fileInput, { target: { files: [mockZip] } });
    expect(screen.getByText('bryfo-backup.zip')).toBeTruthy();

    const passphraseInput = screen.getByLabelText('Migration Decryption Passphrase (optional)');
    fireEvent.change(passphraseInput, { target: { value: 'CorrectHorseBattery99' } });

    const restoreBtn = screen.getByRole('button', { name: 'Restore Migration Bundle' });
    expect((restoreBtn as HTMLButtonElement).disabled).toBe(false);
    fireEvent.click(restoreBtn);

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledTimes(1);
    });

    const [url, init] = fetchMock.mock.calls[0];
    expect(String(url)).toContain('/api/v1/account/restore');
    expect(init?.method).toBe('POST');
    expect(init?.body).toBeInstanceOf(FormData);

    const fd = init?.body as FormData;
    const uploaded = fd.get('file') as File;
    expect(uploaded).toBeInstanceOf(File);
    expect(uploaded.name).toBe('bryfo-backup.zip');
    expect(fd.get('restore_config')).toBe('true');
    expect(fd.get('restore_mail')).toBe('true');
    expect(fd.get('passphrase')).toBe('CorrectHorseBattery99');

    await waitFor(() => {
      expect(screen.getByText('Migration Restore Summary')).toBeTruthy();
    });

    expect(screen.getByText('2 mailbox credentials restored')).toBeTruthy();
    expect(screen.getByText('Accounts: 2 created / 1 merged')).toBeTruthy();
    expect(screen.getByText('5 labels')).toBeTruthy();
    expect(screen.getByText('3 rules')).toBeTruthy();
    expect(screen.getByText('4 templates')).toBeTruthy();
    expect(screen.getByText('12 contacts')).toBeTruthy();
    expect(screen.getByText('Messages: 42 imported / 7 skipped')).toBeTruthy();

    expect(
      screen.getByText('The following accounts need authorization in Mail Settings → Accounts:'),
    ).toBeTruthy();
    expect(screen.getByText('needs-auth@example.com')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Open Mail Settings' })).toBeTruthy();
    expect(onError).toHaveBeenCalledWith(null);
  });

  it('displays localized error alert when server returns 400 INVALID_MIGRATION_PASSPHRASE', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          code: 'INVALID_MIGRATION_PASSPHRASE',
          error: 'raw passphrase error',
        }),
        {
          status: 400,
          headers: { 'Content-Type': 'application/json' },
        },
      ),
    );

    const onError = vi.fn();
    renderCard(onError);

    const fileInput = screen.getByLabelText('Migration Archive (.zip / .json)') as HTMLInputElement;
    const mockZip = new File([new Uint8Array([80, 75, 3, 4])], 'encrypted.zip', {
      type: 'application/zip',
    });
    fireEvent.change(fileInput, { target: { files: [mockZip] } });

    const passphraseInput = screen.getByLabelText('Migration Decryption Passphrase (optional)');
    fireEvent.change(passphraseInput, { target: { value: 'short' } });

    fireEvent.click(screen.getByRole('button', { name: 'Restore Migration Bundle' }));

    await waitFor(() => {
      expect(screen.getByText(commonEn.errors.INVALID_MIGRATION_PASSPHRASE)).toBeTruthy();
    });
    expect(onError).toHaveBeenLastCalledWith(commonEn.errors.INVALID_MIGRATION_PASSPHRASE);
  });

  it('displays zh-CN localized error alert when language is zh-CN', async () => {
    await setLanguagePreference('zh-CN');
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          code: 'INVALID_MIGRATION_PASSPHRASE',
          error: 'raw passphrase error',
        }),
        {
          status: 400,
          headers: { 'Content-Type': 'application/json' },
        },
      ),
    );

    renderCard();

    const fileInput = screen.getByLabelText('选择迁移包文件（.zip / .json）') as HTMLInputElement;
    const mockZip = new File([new Uint8Array([80, 75, 3, 4])], 'encrypted.zip', {
      type: 'application/zip',
    });
    fireEvent.change(fileInput, { target: { files: [mockZip] } });
    fireEvent.click(screen.getByRole('button', { name: '开始恢复数据' }));

    await waitFor(() => {
      expect(screen.getByText(commonZh.errors.INVALID_MIGRATION_PASSPHRASE)).toBeTruthy();
    });
  });
});
