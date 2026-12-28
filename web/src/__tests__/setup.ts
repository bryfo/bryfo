import { i18n } from '@/shared/i18n';
import commonZh from '@/shared/i18n/locales/zh-CN/common.json';
import authZh from '@/shared/i18n/locales/zh-CN/auth.json';
import mailZh from '@/shared/i18n/locales/zh-CN/mail.json';
import billingZh from '@/shared/i18n/locales/zh-CN/billing.json';
import settingsZh from '@/shared/i18n/locales/zh-CN/settings.json';
import commonEn from '@/shared/i18n/locales/en/common.json';
import authEn from '@/shared/i18n/locales/en/auth.json';
import mailEn from '@/shared/i18n/locales/en/mail.json';
import billingEn from '@/shared/i18n/locales/en/billing.json';
import settingsEn from '@/shared/i18n/locales/en/settings.json';

// Preload core + settings/billing bundles synchronously in Vitest so unit tests
// run without needing to wait for production dynamic locale chunks.
i18n.addResourceBundle('zh-CN', 'common', commonZh, true, true);
i18n.addResourceBundle('zh-CN', 'auth', authZh, true, true);
i18n.addResourceBundle('zh-CN', 'mail', mailZh, true, true);
i18n.addResourceBundle('zh-CN', 'billing', billingZh, true, true);
i18n.addResourceBundle('zh-CN', 'settings', settingsZh, true, true);
i18n.addResourceBundle('en', 'common', commonEn, true, true);
i18n.addResourceBundle('en', 'auth', authEn, true, true);
i18n.addResourceBundle('en', 'mail', mailEn, true, true);
i18n.addResourceBundle('en', 'billing', billingEn, true, true);
i18n.addResourceBundle('en', 'settings', settingsEn, true, true);
