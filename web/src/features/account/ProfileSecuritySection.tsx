import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, Fingerprint, Key, Lock, Pencil, Shield } from '@gravity-ui/icons';
import { Alert, Button, Chip, Input, Label as HeroLabel, Surface, TextField, toast } from '@heroui/react';
import { SecuritySettingsPanel } from '@/components/settings/SecuritySettingsPanel';
import { updateOwnProfile } from '@/lib/api/adminExtras';
import { showErrorToast } from '@/lib/api/errorFeedback';
import type { User } from '@/lib/api/types';
import { AccountSectionHeader } from './components/QuotaMeter';

export function ProfileSecuritySection({ user }: { user: User }) {
  const { t } = useTranslation(['settings', 'common']);
  const qc = useQueryClient();

  const [editingName, setEditingName] = useState(false);
  const [nameInput, setNameInput] = useState(user.display_name || '');
  const [savingName, setSavingName] = useState(false);
  const [errMsg, setErrMsg] = useState<string | null>(null);

  useEffect(() => {
    setNameInput(user.display_name || '');
  }, [user.display_name]);

  const hasPassword = user.has_password !== false;
  const hasOidc = Boolean(user.has_oidc);
  const hasPasskeys = Boolean(user.has_passkeys);

  async function handleSaveName() {
    setSavingName(true);
    setErrMsg(null);
    try {
      const res = await updateOwnProfile({ display_name: nameInput.trim() });
      qc.setQueryData(['auth', 'me'], { user: res.user });
      setEditingName(false);
      toast.success(t('settings:accountCenter.profile.nameSaved'));
    } catch (err) {
      showErrorToast(err);
    } finally {
      setSavingName(false);
    }
  }

  return (
    <div className="space-y-5">
      <AccountSectionHeader
        title={t('settings:accountCenter.profile.title')}
        lede={t('settings:accountCenter.profile.lede')}
      />

      {errMsg && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{errMsg}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {/* Kettu-style Identity & Profile Rows */}
      <Surface
        variant="secondary"
        className="divide-y divide-border/60 rounded-2xl border border-border/70 p-5 text-xs"
      >
        <div className="flex flex-wrap items-center justify-between gap-3 pb-4">
          <div className="space-y-0.5">
            <div className="font-semibold text-foreground">
              {t('settings:accountCenter.profile.nameLabel')}
            </div>
            {!editingName && (
              <div className="text-muted">
                {user.display_name?.trim() ? (
                  <span className="font-medium text-foreground">{user.display_name}</span>
                ) : (
                  t('settings:accountCenter.profile.noNameHint')
                )}
              </div>
            )}
          </div>

          {!editingName ? (
            <Button size="sm" variant="secondary" onPress={() => setEditingName(true)}>
              <Pencil className="size-3.5" />
              {t('common:edit')}
            </Button>
          ) : (
            <div className="flex w-full flex-wrap items-end gap-2 pt-1 sm:w-auto">
              <TextField
                aria-label={t('settings:accountCenter.profile.nameLabel')}
                className="min-w-[220px] flex-1"
                value={nameInput}
                onChange={setNameInput}
              >
                <HeroLabel className="sr-only">
                  {t('settings:accountCenter.profile.nameLabel')}
                </HeroLabel>
                <Input
                  autoFocus
                  maxLength={64}
                  placeholder={t('settings:accountCenter.profile.namePlaceholder')}
                  variant="primary"
                />
              </TextField>
              <Button
                size="sm"
                variant="secondary"
                onPress={() => {
                  setNameInput(user.display_name || '');
                  setEditingName(false);
                }}
              >
                {t('common:cancel')}
              </Button>
              <Button
                size="sm"
                variant="primary"
                isPending={savingName}
                onPress={() => void handleSaveName()}
              >
                <Check className="size-3.5" />
                {t('common:save')}
              </Button>
            </div>
          )}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 pt-4">
          <div className="space-y-0.5">
            <div className="font-semibold text-foreground">
              {t('settings:accountCenter.profile.emailLabel')}
            </div>
            <div className="text-muted">
              {t('settings:accountCenter.profile.emailHint', { email: user.email })}
            </div>
          </div>
          <Chip size="sm" variant="soft">
            {user.role === 'admin'
              ? t('settings:accountCenter.profile.roleAdmin')
              : t('settings:accountCenter.profile.roleMember')}
          </Chip>
        </div>
      </Surface>

      {/* Sign-in Methods Summary (Kettu [methods] style) */}
      <Surface
        variant="secondary"
        className="space-y-3 rounded-2xl border border-border/70 p-5 text-xs"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="font-semibold text-foreground">
              {t('settings:accountCenter.methods.title')}
            </div>
            <div className="text-muted">{t('settings:accountCenter.methods.keepOneHint')}</div>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4">
          <div className="flex items-center justify-between rounded-xl bg-surface px-3 py-2.5 ring-1 ring-inset ring-border/45">
            <span className="flex items-center gap-2 font-medium text-foreground">
              <Lock className="size-3.5 text-accent" />
              {t('settings:accountCenter.methods.password')}
            </span>
            <Chip size="sm" variant="soft" color={hasPassword ? 'success' : 'default'}>
              {hasPassword
                ? t('common:enabled')
                : t('settings:accountCenter.methods.notSet')}
            </Chip>
          </div>

          <div className="flex items-center justify-between rounded-xl bg-surface px-3 py-2.5 ring-1 ring-inset ring-border/45">
            <span className="flex items-center gap-2 font-medium text-foreground">
              <Fingerprint className="size-3.5 text-accent" />
              {t('settings:security.signInMethodPasskey', { defaultValue: 'Passkeys' })}
            </span>
            <Chip size="sm" variant="soft" color={hasPasskeys ? 'success' : 'default'}>
              {hasPasskeys
                ? t('settings:security.signInMethodPasskeyOn', { defaultValue: 'Configured' })
                : t('settings:security.signInMethodPasskeyOff', { defaultValue: 'Not set' })}
            </Chip>
          </div>

          <div className="flex items-center justify-between rounded-xl bg-surface px-3 py-2.5 ring-1 ring-inset ring-border/45">
            <span className="flex items-center gap-2 font-medium text-foreground">
              <Key className="size-3.5 text-accent" />
              {t('settings:accountCenter.methods.oidc')}
            </span>
            <Chip size="sm" variant="soft" color={hasOidc ? 'success' : 'default'}>
              {hasOidc
                ? t('settings:accountCenter.methods.linked')
                : t('settings:accountCenter.methods.notLinked')}
            </Chip>
          </div>

          <div className="flex items-center justify-between rounded-xl bg-surface px-3 py-2.5 ring-1 ring-inset ring-border/45">
            <span className="flex items-center gap-2 font-medium text-foreground">
              <Shield className="size-3.5 text-success" />
              {t('settings:accountCenter.methods.totp')}
            </span>
            <Chip size="sm" variant="soft" color={user.totp_enabled ? 'success' : 'default'}>
              {user.totp_enabled
                ? t('settings:security.totpEnabled')
                : t('settings:security.totpDisabled')}
            </Chip>
          </div>
        </div>
      </Surface>

      {/* Appearance, Password, TOTP & Web Push */}
      <SecuritySettingsPanel user={user} onError={setErrMsg} mode="profile_security" />
    </div>
  );
}
