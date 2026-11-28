import { memo, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ComboBox, Input, Label as HeroLabel, ListBox } from '@heroui/react';
import type { PiModelMatch } from '@/lib/api/types';

export interface ModelOption {
  id: string;
  subtitle?: string;
  recommended?: boolean;
  piMatch?: PiModelMatch;
}

interface AIModelPickerProps {
  label: string;
  placeholder: string;
  value: string;
  onChange: (value: string) => void;
  options: ModelOption[];
  modelMatch?: PiModelMatch | null;
  showModelSpecs?: boolean;
  emptyHint?: string;
}

const MAX_VISIBLE_OPTIONS = 50;

export function formatTokenCount(n?: number): string {
  if (!n || n <= 0) return '-';
  if (n >= 1_000_000) {
    const m = n / 1_000_000;
    return `${Number.isInteger(m) ? m : m.toFixed(1)}M`;
  }
  if (n >= 1_000) {
    return `${Math.round(n / 1_000)}K`;
  }
  return String(n);
}

export const AIModelPicker = memo(function AIModelPicker({
  label,
  placeholder,
  value,
  onChange,
  options,
  modelMatch,
  showModelSpecs = false,
  emptyHint,
}: AIModelPickerProps) {
  const { t } = useTranslation(['settings']);
  const [isOpen, setIsOpen] = useState(false);
  const [filterText, setFilterText] = useState('');

  const exactOption = useMemo(
    () => options.find((o) => o.id === value) ?? null,
    [options, value],
  );

  const { visibleOptions, totalMatched } = useMemo(() => {
    const q = isOpen ? filterText.trim().toLowerCase() : '';
    const list = q
      ? options.filter(
          (o) =>
            o.id.toLowerCase().includes(q) ||
            (o.subtitle?.toLowerCase().includes(q) ?? false) ||
            (o.piMatch?.model?.name?.toLowerCase().includes(q) ?? false),
        )
      : options;
    return {
      visibleOptions: list.slice(0, MAX_VISIBLE_OPTIONS),
      totalMatched: list.length,
    };
  }, [isOpen, options, filterText]);

  const resolvedMatch = modelMatch ?? exactOption?.piMatch ?? null;
  const spec = resolvedMatch?.matched ? resolvedMatch.model : undefined;

  return (
    <div className="space-y-1.5">
      <ComboBox
        fullWidth
        allowsCustomValue
        allowsEmptyCollection
        menuTrigger="focus"
        inputValue={value}
        selectedKey={exactOption ? exactOption.id : null}
        defaultFilter={() => true}
        onOpenChange={(open, trigger) => {
          setIsOpen(open);
          if (!open || trigger !== 'input') {
            setFilterText('');
          }
        }}
        onInputChange={(next) => {
          onChange(next);
          setFilterText(next);
        }}
        onSelectionChange={(key) => {
          if (key !== null) {
            onChange(String(key));
            setFilterText('');
            setIsOpen(false);
          }
        }}
      >
        <HeroLabel className="text-xs">{label}</HeroLabel>
        <ComboBox.InputGroup>
          <Input className="font-mono text-xs" placeholder={placeholder} variant="primary" />
          <ComboBox.Trigger />
        </ComboBox.InputGroup>
        <ComboBox.Popover className="z-[100010] max-h-72 overflow-y-auto">
          <ListBox
            renderEmptyState={() => (
              <div className="px-3 py-2.5 text-xs text-muted">
                {emptyHint || t('settings:aiSettings.picker.emptyHint')}
              </div>
            )}
          >
            {visibleOptions.map((opt) => {
              const pm = opt.piMatch?.matched ? opt.piMatch.model : undefined;
              return (
                <ListBox.Item key={opt.id} id={opt.id} textValue={opt.id}>
                  <div className="flex min-w-0 flex-1 flex-col gap-0.5 py-0.5">
                    <div className="flex items-center gap-1.5">
                      <span className="truncate font-mono text-xs text-foreground">{opt.id}</span>
                      {opt.recommended && (
                        <span className="shrink-0 rounded-full bg-accent/15 px-1.5 py-0.5 text-[10px] leading-none font-medium text-accent">
                          {t('settings:aiSettings.picker.recommended')}
                        </span>
                      )}
                    </div>
                    {(pm || opt.subtitle) && (
                      <div className="flex flex-wrap items-center gap-1 text-[10px] text-muted">
                        {pm ? (
                          <>
                            <span>
                              {t('settings:aiSettings.picker.contextLabel', {
                                size: formatTokenCount(pm.context_window),
                              })}
                            </span>
                            {pm.max_tokens > 0 && (
                              <span>
                                ·{' '}
                                {t('settings:aiSettings.picker.maxOutputLabel', {
                                  size: formatTokenCount(pm.max_tokens),
                                })}
                              </span>
                            )}
                            {pm.reasoning && (
                              <span className="text-accent">
                                · {t('settings:aiSettings.picker.reasoningBadge')}
                              </span>
                            )}
                            {pm.input?.includes('image') && (
                              <span>· {t('settings:aiSettings.picker.visionBadge')}</span>
                            )}
                          </>
                        ) : (
                          <span>{opt.subtitle}</span>
                        )}
                      </div>
                    )}
                  </div>
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              );
            })}
          </ListBox>
          {isOpen && totalMatched > MAX_VISIBLE_OPTIONS && (
            <div className="border-t border-border/60 px-3 py-1.5 text-[11px] text-muted">
              {t('settings:aiSettings.picker.truncatedHint', {
                visible: MAX_VISIBLE_OPTIONS,
                total: totalMatched,
              })}
            </div>
          )}
        </ComboBox.Popover>
      </ComboBox>

      {showModelSpecs && value.trim() !== '' && spec && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 px-1 text-[11px] text-muted">
          <span>
            {t('settings:aiSettings.picker.contextLabel', {
              size: formatTokenCount(spec.context_window),
            })}
          </span>
          {spec.max_tokens > 0 && (
            <span>
              ·{' '}
              {t('settings:aiSettings.picker.maxOutputSpec', {
                size: formatTokenCount(spec.max_tokens),
              })}
            </span>
          )}
          <span>
            ·{' '}
            {spec.input?.includes('image')
              ? t('settings:aiSettings.picker.inputImageText')
              : t('settings:aiSettings.picker.inputTextOnly')}
          </span>
          {spec.reasoning && (
            <span className="font-medium text-accent">
              · {t('settings:aiSettings.picker.reasoningModelBadge')}
            </span>
          )}
        </div>
      )}
    </div>
  );
});
