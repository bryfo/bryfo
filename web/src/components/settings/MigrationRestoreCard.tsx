import { useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowUpFromLine, CircleCheck, Key, Lock, ShieldCheck } from '@gravity-ui/icons';
import {
  Alert,
  Button,
  Checkbox,
  Chip,
  Input,
  Label,
  Spinner,
  Surface,
  TextField,
  toast,
} from '@heroui/react';
import { ApiError, api } from '@/lib/api/client';
import { isPlainEnterSubmit } from '@/lib/ime';
import type { MigrationRestoreSummary } from '@/lib/api/types';
import { formatLocaleBytes, translateErrorCode } from '@/shared/i18n';
import { useInlineStepUp } from './SecuritySettingsPanel';

export function MigrationRestoreCard({ onError }: { onError?: (msg: string | null) => void }) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();
  const navigate = useNavigate();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const { runWithStepUp, stepUpElement } = useInlineStepUp();

  const [file, setFile] = useState<File | null>(null);
  const [restoreConfig, setRestoreConfig] = useState(true);
  const [restoreMail, setRestoreMail] = useState(true);
  const [passphrase, setPassphrase] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [summary, setSummary] = useState<MigrationRestoreSummary | null>(null);

  function clearError() {
    setErrorMsg(null);
    onError?.(null);
  }

  function handleFileChange(e: React.ChangeEvent<HTMLInputElement>) {
    const picked = e.target.files?.[0] ?? null;
    setFile(picked);
    setSummary(null);
    clearError();
  }

  async function handleSubmit() {
    if (!file || (!restoreConfig && !restoreMail) || submitting) return;
    clearError();
    setSummary(null);
    setSubmitting(true);
    try {
      const res = await runWithStepUp(() =>
        api.restoreAccountMigration({
          file,
          restoreConfig,
          restoreMail,
          passphrase: passphrase || undefined,
        }),
      );
      if (!res) return;
      setSummary(res.result);
      setPassphrase('');
      await Promise.all([
        qc.invalidateQueries({ queryKey: ['accounts'] }),
        qc.invalidateQueries({ queryKey: ['labels'] }),
        qc.invalidateQueries({ queryKey: ['rules'] }),
        qc.invalidateQueries({ queryKey: ['templates'] }),
        qc.invalidateQueries({ queryKey: ['contacts'] }),
        qc.invalidateQueries({ queryKey: ['threads'] }),
        qc.invalidateQueries({ queryKey: ['my-ai-config'] }),
        qc.invalidateQueries({ queryKey: ['privacy', 'my-config'] }),
        qc.invalidateQueries({ queryKey: ['my-privacy-config'] }),
        qc.invalidateQueries({ queryKey: ['privacy', 'trusted-senders'] }),
      ]);
      toast.success(
        t('settings:migration.restoreSuccess', {
          defaultValue: 'Migration archive restored.',
        }),
      );
    } catch (err) {
      let msg: string;
      if (err instanceof ApiError && err.code) {
        msg = translateErrorCode(err.code, err.message);
      } else {
        msg = err instanceof Error ? err.message : t('common:errors.INTERNAL_ERROR');
      }
      setErrorMsg(msg);
      onError?.(msg);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Surface variant="secondary" className="space-y-4 rounded-2xl border border-border/50 p-4">
      {stepUpElement}
      <div className="flex items-start gap-2.5">
        <ArrowUpFromLine className="mt-0.5 size-4 shrink-0 text-accent" />
        <div className="min-w-0 space-y-1">
          <div className="text-sm font-semibold text-foreground">
            {t('settings:migration.restoreTitle', {
              defaultValue: 'Restore from Migration Archive',
            })}
          </div>
          <p className="text-xs leading-relaxed text-muted">
            {t('settings:migration.restoreDesc', {
              defaultValue:
                'Import a Bryfo config bundle (.json/.zip) or full archive (.zip) to restore mailboxes, rules, labels, templates, contacts, and offline mail.',
            })}
          </p>
        </div>
      </div>

      {errorMsg && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description className="text-xs">{errorMsg}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <div className="space-y-3">
        <div className="space-y-1.5">
          <div className="text-xs font-medium text-foreground">
            {t('settings:migration.fileLabel', { defaultValue: 'Archive File' })}
          </div>
          <input
            ref={fileInputRef}
            type="file"
            tabIndex={-1}
            accept=".zip,.json,application/zip,application/json"
            className="sr-only"
            aria-label={t('settings:migration.fileLabel', { defaultValue: 'Archive File' })}
            onChange={handleFileChange}
          />
          <div className="flex flex-wrap items-center gap-2.5 rounded-xl border border-border/50 bg-surface px-3 py-2">
            <Button
              size="sm"
              variant="secondary"
              isDisabled={submitting}
              onPress={() => {
                if (fileInputRef.current) {
                  fileInputRef.current.value = '';
                  fileInputRef.current.click();
                }
              }}
            >
              <ArrowUpFromLine className="size-3.5" />
              {t('settings:migration.chooseFileBtn', { defaultValue: 'Choose File' })}
            </Button>
            {file ? (
              <div className="flex min-w-0 flex-1 items-center gap-2 text-xs">
                <span className="truncate font-medium text-foreground">{file.name}</span>
                <span className="shrink-0 font-mono text-[11px] tabular-nums text-muted">
                  {formatLocaleBytes(file.size)}
                </span>
              </div>
            ) : (
              <span className="text-xs text-muted">
                {t('settings:migration.filePlaceholder', {
                  defaultValue: 'Select a .zip or .json Bryfo export file',
                })}
              </span>
            )}
          </div>
        </div>

        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <Checkbox
            isSelected={restoreConfig}
            isDisabled={submitting}
            onChange={setRestoreConfig}
          >
            <Checkbox.Content className="text-xs text-foreground">
              <Checkbox.Control>
                <Checkbox.Indicator />
              </Checkbox.Control>
              <span>
                {t('settings:migration.restoreConfigOption', {
                  defaultValue: 'Restore accounts, rules, labels, templates & contacts',
                })}
              </span>
            </Checkbox.Content>
          </Checkbox>

          <Checkbox
            isSelected={restoreMail}
            isDisabled={submitting}
            onChange={setRestoreMail}
          >
            <Checkbox.Content className="text-xs text-foreground">
              <Checkbox.Control>
                <Checkbox.Indicator />
              </Checkbox.Control>
              <span>
                {t('settings:migration.restoreMailOption', {
                  defaultValue: 'Restore offline messages from archive',
                })}
              </span>
            </Checkbox.Content>
          </Checkbox>
        </div>

        <TextField type="password" value={passphrase} onChange={setPassphrase}>
          <Label className="flex items-center gap-1.5 text-xs font-medium text-foreground">
            <Lock className="size-3.5 text-muted" />
            <span>
              {t('settings:migration.restorePassphraseLabel', {
                defaultValue: 'Migration Passphrase (Optional)',
              })}
            </span>
          </Label>
          <Input
            variant="primary"
            autoComplete="off"
            placeholder={t('settings:migration.restorePassphrasePlaceholder', {
              defaultValue: 'Enter the passphrase used during export',
            })}
            disabled={submitting}
            onKeyDown={(e) => {
              if (isPlainEnterSubmit(e) && file && (restoreConfig || restoreMail) && !submitting) {
                e.preventDefault();
                void handleSubmit();
              }
            }}
          />
          <p className="text-[11px] leading-relaxed text-muted">
            {t('settings:migration.restorePassphraseHint', {
              defaultValue:
                'Leave blank if the export did not encrypt credentials, or enter the ≥12-character passphrase used during export to automatically restore mailbox and AI credentials.',
            })}
          </p>
        </TextField>

        <div className="flex items-center justify-end">
          <Button
            size="sm"
            variant="primary"
            isPending={submitting}
            isDisabled={!file || (!restoreConfig && !restoreMail) || submitting}
            onPress={() => void handleSubmit()}
          >
            {submitting ? (
              <Spinner size="sm" color="current" />
            ) : (
              <ArrowUpFromLine className="size-3.5" />
            )}
            {submitting
              ? t('settings:migration.restoringBtn', { defaultValue: 'Restoring...' })
              : t('settings:migration.restoreBtn', { defaultValue: 'Restore Archive' })}
          </Button>
        </div>
      </div>

      {summary && (
        <div className="space-y-3 rounded-xl border border-border/50 bg-surface p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
              <CircleCheck className="size-4 text-success" />
              <span>
                {t('settings:migration.summaryTitle', { defaultValue: 'Restore Summary' })}
              </span>
            </div>
            {summary.has_credentials_vault && (
              <Chip
                size="sm"
                variant="soft"
                color={summary.credentials_unlocked ? 'success' : 'warning'}
                className="text-[11px] tabular-nums"
              >
                <ShieldCheck className="size-3" />
                {summary.credentials_unlocked
                  ? t('settings:migration.summaryCredsRestored', {
                      count: summary.accounts_credentials_restored,
                      defaultValue: '{{count}} mailbox credentials restored',
                    })
                  : t('settings:migration.summaryCredsLocked', {
                      defaultValue: 'Credentials vault locked (passphrase not provided)',
                    })}
              </Chip>
            )}
          </div>

          <div className="flex flex-wrap gap-2">
            <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
              {t('settings:migration.summaryAccounts', {
                created: summary.accounts_created,
                updated: summary.accounts_updated,
                defaultValue: 'Accounts: {{created}} created / {{updated}} merged',
              })}
            </Chip>
            {!summary.has_credentials_vault && summary.accounts_credentials_restored > 0 && (
              <Chip size="sm" variant="soft" color="success" className="text-[11px] tabular-nums">
                {t('settings:migration.summaryCredsRestored', {
                  count: summary.accounts_credentials_restored,
                  defaultValue: '{{count}} mailbox credentials restored',
                })}
              </Chip>
            )}
            <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
              {t('settings:migration.summaryLabels', {
                count: summary.labels_restored,
                defaultValue: '{{count}} labels',
              })}
            </Chip>
            <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
              {t('settings:migration.summaryRules', {
                count: summary.rules_restored,
                defaultValue: '{{count}} rules',
              })}
            </Chip>
            <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
              {t('settings:migration.summaryTemplates', {
                count: summary.templates_restored,
                defaultValue: '{{count}} templates',
              })}
            </Chip>
            <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
              {t('settings:migration.summaryContacts', {
                count: summary.contacts_restored,
                defaultValue: '{{count}} contacts',
              })}
            </Chip>
            <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
              {t('settings:migration.summaryMessages', {
                imported: summary.messages_imported,
                skipped: summary.messages_skipped,
                defaultValue: 'Messages: {{imported}} imported / {{skipped}} skipped',
              })}
            </Chip>
            {summary.messages_failed > 0 && (
              <Chip size="sm" variant="soft" color="warning" className="text-[11px] tabular-nums">
                {t('settings:migration.summaryFailed', {
                  count: summary.messages_failed,
                  defaultValue: '{{count}} failed',
                })}
              </Chip>
            )}
            {summary.trusted_senders_restored > 0 && (
              <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
                {t('settings:migration.summaryTrustedSenders', {
                  count: summary.trusted_senders_restored,
                  defaultValue: '{{count}} trusted senders',
                })}
              </Chip>
            )}
            {summary.screener_senders_restored > 0 && (
              <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
                {t('settings:migration.summaryScreener', {
                  count: summary.screener_senders_restored,
                  defaultValue: '{{count}} screener entries',
                })}
              </Chip>
            )}
            {summary.unsubscribed_restored > 0 && (
              <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
                {t('settings:migration.summaryUnsubscribed', {
                  count: summary.unsubscribed_restored,
                  defaultValue: '{{count}} unsubscribed',
                })}
              </Chip>
            )}
            {summary.notes_restored > 0 && (
              <Chip size="sm" variant="soft" className="text-[11px] tabular-nums">
                {t('settings:migration.summaryNotes', {
                  count: summary.notes_restored,
                  defaultValue: '{{count}} notes',
                })}
              </Chip>
            )}
            {summary.privacy_restored && (
              <Chip size="sm" variant="soft" color="success" className="text-[11px]">
                {t('settings:migration.summaryPrivacy', {
                  defaultValue: 'Privacy dictionary restored',
                })}
              </Chip>
            )}
            {summary.ai_config_restored && (
              <Chip size="sm" variant="soft" color="success" className="text-[11px]">
                {t('settings:migration.summaryAiConfig', {
                  defaultValue: 'AI config restored',
                })}
              </Chip>
            )}
            {summary.ai_key_restored && (
              <Chip size="sm" variant="soft" color="success" className="text-[11px]">
                {t('settings:migration.summaryAiKey', {
                  defaultValue: 'AI API key restored',
                })}
              </Chip>
            )}
            {summary.alias_key_restored && (
              <Chip size="sm" variant="soft" color="success" className="text-[11px]">
                {t('settings:migration.summaryAliasKey', {
                  defaultValue: 'Alias API key restored',
                })}
              </Chip>
            )}
          </div>

          {summary.auth_required_accounts.length > 0 && (
            <Alert status="warning">
              <Alert.Indicator />
              <Alert.Content className="space-y-2.5">
                <Alert.Description className="text-xs leading-relaxed">
                  {t('settings:migration.summaryAuthRequiredHint', {
                    defaultValue:
                      'The following mailbox accounts need to be re-authorized before syncing:',
                  })}
                </Alert.Description>
                <div className="flex flex-wrap gap-1.5">
                  {summary.auth_required_accounts.map((email) => (
                    <Chip key={email} size="sm" variant="soft" color="warning" className="text-[11px]">
                      <Key className="size-3" />
                      {email}
                    </Chip>
                  ))}
                </div>
                <div>
                  <Button size="sm" variant="secondary" onPress={() => navigate('/mail?settings=accounts')}>
                    <Key className="size-3.5" />
                    {t('settings:migration.goAuthorizeAccountsBtn', {
                      defaultValue: 'Go to Account Settings',
                    })}
                  </Button>
                </div>
              </Alert.Content>
            </Alert>
          )}
        </div>
      )}
    </Surface>
  );
}
