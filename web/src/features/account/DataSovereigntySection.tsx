import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert } from '@heroui/react';
import { MigrationRestoreCard } from '@/components/settings/MigrationRestoreCard';
import { PersonalPrivacyPanel } from '@/components/settings/PersonalPrivacyPanel';
import { SecuritySettingsPanel } from '@/components/settings/SecuritySettingsPanel';
import type { User } from '@/lib/api/types';
import { AccountSectionHeader, DualImpactChecklist } from './components/QuotaMeter';

export function DataSovereigntySection({
  user,
  isLocalMode = false,
}: {
  user: User;
  isLocalMode?: boolean;
}) {
  const { t } = useTranslation(['settings', 'common']);
  const [errMsg, setErrMsg] = useState<string | null>(null);

  return (
    <div className="space-y-5">
      <AccountSectionHeader
        title={t('settings:accountCenter.data.title')}
        lede={t('settings:accountCenter.data.lede')}
      />

      {errMsg && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{errMsg}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {/* Personal AI PII Redaction Dictionary & Live Sandbox */}
      <PersonalPrivacyPanel />

      {/* Offline Migration Archive Restore */}
      <MigrationRestoreCard onError={setErrMsg} />

      {/* GDPR Full Archive Export & Account Erasure */}
      <div className="space-y-3 pt-2">
        {!isLocalMode && (
          <DualImpactChecklist
            deletedTitle={t('settings:security.deleteImpact.deletedTitle')}
            deletedItems={[
              t('settings:security.deleteImpact.deletedAccount'),
              t('settings:security.deleteImpact.deletedCache'),
              t('settings:security.deleteImpact.deletedAiAndTokens'),
            ]}
            keptTitle={t('settings:security.deleteImpact.keptTitle')}
            keptItems={[
              t('settings:security.deleteImpact.keptRemoteMail'),
              t('settings:security.deleteImpact.keptRemoteFolders'),
            ]}
          />
        )}

        <SecuritySettingsPanel
          user={user}
          onError={setErrMsg}
          mode="data_danger"
          hideDeleteAccount={isLocalMode}
        />
      </div>
    </div>
  );
}
