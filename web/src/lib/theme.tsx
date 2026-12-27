import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Display, Moon, Sun } from '@gravity-ui/icons';
import { Tooltip, useTheme } from '@heroui/react';
import * as m from 'motion/react-m';
import { cn } from '@/lib/utils';

export type ThemeMode = 'light' | 'dark' | 'system';
export type ThemeSkin = 'contrast' | 'default' | 'glass' | 'mouve' | 'brutalism';

export const DEFAULT_SKIN: ThemeSkin = 'contrast';
const SKIN_STORAGE_KEY = 'bryfo-skin';
const SKIN_DEFAULT_MIGRATED_KEY = 'bryfo-skin-v2';

export const THEME_SKINS: {
  key: ThemeSkin;
  labelKey: string;
  descKey: string;
  label: string;
  desc: string;
  swatch: [string, string, string];
  swatchGradient?: string;
}[] = [
  {
    key: 'contrast',
    labelKey: 'theme.skins.contrast.label',
    descKey: 'theme.skins.contrast.desc',
    label: 'High Contrast',
    desc: 'WCAG AAA contrast and crisp 1.5px borders',
    swatch: ['#ffffff', '#0038a8', '#000000'],
    swatchGradient: 'linear-gradient(135deg, #ffffff 0%, #ffffff 48%, #000000 52%, #000000 100%)',
  },
  {
    key: 'default',
    labelKey: 'theme.skins.default.label',
    descKey: 'theme.skins.default.desc',
    label: 'Default',
    desc: 'Clean contrast and standard radii',
    swatch: ['#ffffff', '#2563eb', '#18181b'],
  },
  {
    key: 'glass',
    labelKey: 'theme.skins.glass.label',
    descKey: 'theme.skins.glass.desc',
    label: 'Glass',
    desc: 'Soft ambient gradient and frosted layers',
    swatch: ['#ecfeff', '#06b6d4', '#38bdf8'],
  },
  {
    key: 'mouve',
    labelKey: 'theme.skins.mouve.label',
    descKey: 'theme.skins.mouve.desc',
    label: 'Mouve',
    desc: 'Lavender tones with tactile highlights',
    swatch: ['#f5f0fa', '#9333ea', '#312342'],
  },
  {
    key: 'brutalism',
    labelKey: 'theme.skins.brutalism.label',
    descKey: 'theme.skins.brutalism.desc',
    label: 'Brutalism',
    desc: 'Sharp zero-radius frames and crisp motion',
    swatch: ['#fafafa', '#18181b', '#71717a'],
  },
];

function isValidSkin(raw: string | null): raw is ThemeSkin {
  return (
    raw === 'contrast' ||
    raw === 'default' ||
    raw === 'glass' ||
    raw === 'mouve' ||
    raw === 'brutalism'
  );
}

export function readStoredSkin(): ThemeSkin {
  if (typeof window === 'undefined') return DEFAULT_SKIN;
  try {
    const migrated = localStorage.getItem(SKIN_DEFAULT_MIGRATED_KEY) === '1';
    let raw = localStorage.getItem(SKIN_STORAGE_KEY);
    if (!migrated) {
      if (!raw || raw === 'default') {
        raw = DEFAULT_SKIN;
        localStorage.setItem(SKIN_STORAGE_KEY, DEFAULT_SKIN);
      }
      localStorage.setItem(SKIN_DEFAULT_MIGRATED_KEY, '1');
    }
    if (isValidSkin(raw)) {
      return raw;
    }
  } catch {
    // ignore storage errors
  }
  return DEFAULT_SKIN;
}

interface ThemeContextValue {
  theme: ThemeMode;
  resolvedTheme: 'light' | 'dark';
  setTheme: (mode: ThemeMode) => void;
  skin: ThemeSkin;
  setSkin: (skin: ThemeSkin) => void;
}

const ThemeContext = createContext<ThemeContextValue>({
  theme: 'system',
  resolvedTheme: 'dark',
  setTheme: () => {},
  skin: DEFAULT_SKIN,
  setSkin: () => {},
});

export function ThemeProvider({ children }: { children: ReactNode }) {
  const { theme, resolvedTheme, setTheme } = useTheme('system');
  const [skin, setSkinState] = useState<ThemeSkin>(readStoredSkin);

  useEffect(() => {
    if (typeof document === 'undefined') return;
    const meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
    if (meta) {
      meta.content = theme === 'light' || theme === 'dark' ? theme : 'light dark';
    }
  }, [theme]);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onStorage = (e: StorageEvent) => {
      if (e.key === 'heroui-theme') {
        const next = e.newValue === 'light' || e.newValue === 'dark' ? e.newValue : 'system';
        setTheme(next);
      } else if (e.key === SKIN_STORAGE_KEY && isValidSkin(e.newValue)) {
        setSkinState(e.newValue);
      }
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, [setTheme]);

  useEffect(() => {
    if (typeof document === 'undefined') return;
    document.documentElement.setAttribute('data-skin', skin);
    try {
      localStorage.setItem(SKIN_STORAGE_KEY, skin);
      localStorage.setItem(SKIN_DEFAULT_MIGRATED_KEY, '1');
    } catch {
      // ignore storage errors
    }
  }, [skin]);

  const setSkin = useCallback((next: ThemeSkin) => {
    setSkinState(next);
  }, []);

  const value = useMemo<ThemeContextValue>(
    () => ({
      theme: (theme === 'light' || theme === 'dark' || theme === 'system' ? theme : 'system') as ThemeMode,
      resolvedTheme: resolvedTheme === 'light' ? 'light' : 'dark',
      setTheme: (next: ThemeMode) => setTheme(next),
      skin,
      setSkin,
    }),
    [theme, resolvedTheme, setTheme, skin, setSkin],
  );

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useAppTheme() {
  return useContext(ThemeContext);
}

const OPTIONS: { key: ThemeMode; labelKey: string; label: string; icon: typeof Sun }[] = [
  { key: 'light', labelKey: 'theme.modes.light', label: 'Light', icon: Sun },
  { key: 'dark', labelKey: 'theme.modes.dark', label: 'Dark', icon: Moon },
  { key: 'system', labelKey: 'theme.modes.system', label: 'System', icon: Display },
];

export function ThemeSwitcher({ compact = false, idPrefix = 'theme' }: { compact?: boolean; idPrefix?: string }) {
  const { t } = useTranslation('common');
  const { theme, setTheme } = useAppTheme();

  return (
    <div
      role="radiogroup"
      aria-label={t('theme.modeAria', { defaultValue: 'Theme mode' })}
      className={cn(
        'inline-flex items-center rounded-xl bg-default/70 p-0.5',
        compact ? 'gap-0.5' : 'gap-1 p-1',
      )}
    >
      {OPTIONS.map(({ key, labelKey, label: fallbackLabel, icon: Icon }) => {
        const label = t(labelKey, { defaultValue: fallbackLabel });
        const active = theme === key;
        const btn = (
          <button
            key={key}
            type="button"
            role="radio"
            aria-checked={active}
            aria-label={label}
            onClick={() => setTheme(key)}
            className={cn(
              'relative z-10 inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-lg font-medium transition-colors',
              compact ? 'size-6' : 'px-2.5 py-1.5 text-xs',
              active ? 'text-foreground' : 'text-muted hover:text-foreground',
            )}
          >
            {active && (
              <m.span
                layoutId={`${idPrefix}-pill`}
                transition={{ type: 'spring', bounce: 0.15, duration: 0.3 }}
                className="absolute inset-0 -z-10 rounded-lg bg-surface shadow-surface ring-1 ring-inset ring-border/55"
              />
            )}
            <Icon className="size-3.5 shrink-0" />
            {!compact && <span>{label}</span>}
          </button>
        );

        if (!compact) return btn;
        return (
          <Tooltip key={key} delay={350}>
            <Tooltip.Trigger>{btn}</Tooltip.Trigger>
            <Tooltip.Content>
              <p className="text-xs">{label}</p>
            </Tooltip.Content>
          </Tooltip>
        );
      })}
    </div>
  );
}

export function ThemeSkinPicker({
  compact = false,
  idPrefix = 'skin',
}: {
  compact?: boolean;
  idPrefix?: string;
}) {
  const { t } = useTranslation('common');
  const { skin, setSkin } = useAppTheme();
  const groupAriaLabel = t('theme.skinAria', { defaultValue: 'Interface skin' });

  if (compact) {
    return (
      <div
        role="radiogroup"
        aria-label={groupAriaLabel}
        className="inline-flex items-center gap-0.5 rounded-xl bg-default/70 p-0.5"
      >
        {THEME_SKINS.map((item) => {
          const active = skin === item.key;
          const label = t(item.labelKey, { defaultValue: item.label });
          return (
            <Tooltip key={item.key} delay={300}>
              <Tooltip.Trigger>
                <button
                  type="button"
                  role="radio"
                  aria-checked={active}
                  aria-label={label}
                  onClick={() => setSkin(item.key)}
                  className={cn(
                    'relative z-10 inline-flex size-6 cursor-pointer items-center justify-center rounded-lg transition-transform active:scale-90',
                    active && 'ring-1 ring-inset ring-accent',
                  )}
                >
                  {active && (
                    <m.span
                      layoutId={`${idPrefix}-dot-pill`}
                      transition={{ type: 'spring', bounce: 0.15, duration: 0.28 }}
                      className="absolute inset-0 -z-10 rounded-lg bg-surface shadow-surface"
                    />
                  )}
                  <span
                    className="size-3 rounded-full ring-1 ring-foreground/25"
                    style={{
                      background:
                        item.swatchGradient ??
                        `linear-gradient(135deg, ${item.swatch[0]} 0%, ${item.swatch[1]} 65%, ${item.swatch[2]} 100%)`,
                    }}
                  />
                </button>
              </Tooltip.Trigger>
              <Tooltip.Content>
                <p className="text-xs font-medium">{label}</p>
              </Tooltip.Content>
            </Tooltip>
          );
        })}
      </div>
    );
  }

  return (
    <div role="radiogroup" aria-label={groupAriaLabel} className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
      {THEME_SKINS.map((item) => {
        const active = skin === item.key;
        const label = t(item.labelKey, { defaultValue: item.label });
        const desc = t(item.descKey, { defaultValue: item.desc });
        return (
          <button
            key={item.key}
            type="button"
            role="radio"
            aria-checked={active}
            aria-label={label}
            onClick={() => setSkin(item.key)}
            className={cn(
              'relative flex cursor-pointer items-center gap-3 rounded-2xl border p-3 text-left transition-colors',
              active
                ? 'border-accent bg-accent/8 shadow-surface'
                : 'border-border bg-surface hover:bg-default/50',
            )}
          >
            <span
              className="flex size-9 shrink-0 items-center justify-center rounded-xl border border-border/70 shadow-xs"
              style={{
                background:
                  item.swatchGradient ??
                  `linear-gradient(135deg, ${item.swatch[0]} 0%, ${item.swatch[1]} 60%, ${item.swatch[2]} 100%)`,
              }}
            />
            <div className="min-w-0 flex-1">
              <div className="flex items-center justify-between gap-2">
                <span className="text-sm font-medium text-foreground">{label}</span>
                {active && (
                  <span className="size-2 shrink-0 rounded-full bg-accent" />
                )}
              </div>
              <p className="mt-0.5 text-xs text-muted">{desc}</p>
            </div>
          </button>
        );
      })}
    </div>
  );
}
