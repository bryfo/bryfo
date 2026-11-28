import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert } from '@heroui/react';
import { PrivacyFilterPanel } from '@/features/admin/components/PrivacyFilterPanel';

export function AdminPrivacyPage() {
  const { t } = useTranslation(['admin']);
  const [errMsg, setErrMsg] = useState<string | null>(null);

  return (
    <div className="space-y-5">
      <h1 className="text-xl font-semibold">{t('admin:nav.privacy')}</h1>
      {errMsg && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{errMsg}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}
      <PrivacyFilterPanel onError={setErrMsg} />
    </div>
  );
}
