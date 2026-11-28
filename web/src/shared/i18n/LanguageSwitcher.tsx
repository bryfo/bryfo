import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Globe } from '@gravity-ui/icons';
import { Button, Dropdown, Label } from '@heroui/react';
import {
  getActiveLocale,
  getLanguagePreference,
  i18n,
  normalizeLocale,
  setLanguagePreference,
  type LanguagePreference,
} from './index';

interface LanguageSwitcherProps {
  compact?: boolean;
  className?: string;
}

export function LanguageSwitcher({ compact = false, className }: LanguageSwitcherProps) {
  const { t } = useTranslation('common');
  const [pref, setPref] = useState<LanguagePreference>(() => getLanguagePreference());

  useEffect(() => {
    if (typeof document !== 'undefined') {
      const active = getActiveLocale();
      document.documentElement.lang = active;
      document.documentElement.setAttribute('lang', active);
    }
    const onChanged = (lng: string) => {
      setPref(getLanguagePreference());
      if (typeof document !== 'undefined') {
        const normalized = normalizeLocale(lng);
        document.documentElement.lang = normalized;
        document.documentElement.setAttribute('lang', normalized);
      }
    };
    i18n.on('languageChanged', onChanged);
    return () => {
      i18n.off('languageChanged', onChanged);
    };
  }, []);

  const currentLabel =
    pref === 'zh-CN'
      ? t('language.zhCN')
      : pref === 'en'
        ? t('language.en')
        : t('language.auto');

  const handleSelect = async (key: React.Key) => {
    const next = String(key) as LanguagePreference;
    if (next !== 'auto' && next !== 'zh-CN' && next !== 'en') return;
    setPref(next);
    await setLanguagePreference(next);
  };

  return (
    <Dropdown>
      <Button
        size="sm"
        variant="ghost"
        className={className}
        aria-label={t('language.label')}
      >
        <Globe className="size-4 shrink-0" />
        {!compact && <span className="text-xs font-medium">{currentLabel}</span>}
      </Button>
      <Dropdown.Popover className="z-[100010]">
        <Dropdown.Menu
          aria-label={t('language.label')}
          selectionMode="single"
          selectedKeys={new Set([pref])}
          onAction={handleSelect}
        >
          <Dropdown.Item id="auto" textValue={t('language.auto')}>
            <Label>{t('language.auto')}</Label>
          </Dropdown.Item>
          <Dropdown.Item id="zh-CN" textValue={t('language.zhCN')}>
            <Label>{t('language.zhCN')}</Label>
          </Dropdown.Item>
          <Dropdown.Item id="en" textValue={t('language.en')}>
            <Label>{t('language.en')}</Label>
          </Dropdown.Item>
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );
}
