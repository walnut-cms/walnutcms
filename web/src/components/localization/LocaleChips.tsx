import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import type { EntryTranslationSummary, SiteLocale } from '@/lib/api';
import {
  archivedStagePresentation,
  contentStagePresentation,
} from '@/lib/contentStatus';
import { cn } from '@/lib/utils';

/**
 * One small chip per site language on a content row: solid where the entry
 * has a translation, which it links to, and dashed where it is missing.
 */
export function LocaleChips({
  locales,
  translations,
  entryPath,
  currentEntryId,
}: {
  locales: SiteLocale[];
  translations: EntryTranslationSummary[];
  /** The editor path of a translation. */
  entryPath: (entryId: string) => string;
  /** The row's own entry, which is not linked. */
  currentEntryId: string;
}) {
  const { t } = useTranslation('content');
  const byLocale = new Map(
    translations.map((translation) => [translation.locale, translation]),
  );

  return (
    <ul
      className="flex flex-wrap items-center gap-1"
      aria-label={t('locales.chipsLabel')}
    >
      {locales.map((locale) => {
        const translation = byLocale.get(locale.code);
        const chipClass =
          'inline-flex h-5 min-w-7 items-center justify-center rounded border px-1 font-mono text-[11px] uppercase leading-none';
        if (!translation) {
          return (
            <li key={locale.code}>
              <span
                className={cn(
                  chipClass,
                  'border-dashed border-border text-muted-foreground/70',
                )}
                title={t('locales.missing', { name: locale.name })}
              >
                {locale.code}
                <span className="sr-only">
                  {t('locales.missing', { name: locale.name })}
                </span>
              </span>
            </li>
          );
        }
        const stage = translation.is_archived
          ? archivedStagePresentation()
          : contentStagePresentation(translation.stage_key ?? '');
        const label = t('locales.present', {
          name: locale.name,
          stage: stage.label,
        });
        const chip = (
          <span
            className={cn(
              chipClass,
              'border-border bg-muted/60 text-foreground',
              translation.is_archived && 'text-muted-foreground',
              translation.entry_id !== currentEntryId &&
                'hover:bg-accent hover:text-accent-foreground',
            )}
            title={label}
          >
            {locale.code}
            <span className="sr-only">{label}</span>
          </span>
        );
        return (
          <li key={locale.code}>
            {translation.entry_id === currentEntryId ? (
              chip
            ) : (
              <Link
                to={entryPath(translation.entry_id)}
                onClick={(event) => event.stopPropagation()}
                className="rounded focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/35"
              >
                {chip}
              </Link>
            )}
          </li>
        );
      })}
    </ul>
  );
}
