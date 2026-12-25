import { Translate } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import type { SiteLocale } from '@/lib/api';
import { cn } from '@/lib/utils';

export const ALL_LOCALES = 'all';

/**
 * Picks one of the site's languages, optionally with "All languages". The
 * default language is marked so editors know which one reads fall back to.
 */
export function LocaleSelect({
  id,
  value,
  locales,
  onChange,
  includeAll = false,
  label,
  className,
}: {
  id?: string;
  value: string;
  locales: SiteLocale[];
  onChange: (value: string) => void;
  includeAll?: boolean;
  /** Accessible name when no visible label points at the control. */
  label?: string;
  className?: string;
}) {
  const { t } = useTranslation('content');
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger
        id={id}
        aria-label={label ?? t('locales.select')}
        className={cn('w-full sm:w-48', className)}
      >
        <Translate className="text-muted-foreground" aria-hidden="true" />
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        {includeAll && (
          <SelectItem value={ALL_LOCALES}>{t('locales.all')}</SelectItem>
        )}
        {locales.map((locale) => (
          <SelectItem key={locale.code} value={locale.code}>
            {locale.is_default
              ? t('locales.optionDefault', { name: locale.name })
              : locale.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
