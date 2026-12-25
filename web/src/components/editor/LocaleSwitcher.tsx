import {
  ArrowsClockwise,
  CaretDown,
  Check,
  Copy,
  Plus,
  Sparkle,
  Translate,
} from '@phosphor-icons/react';
import { memo } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import type { EntryTranslation, SiteLocale } from '@/lib/api';
import {
  archivedStagePresentation,
  contentStagePresentation,
} from '@/lib/contentStatus';
import { cn } from '@/lib/utils';
import { localeName } from './translation';

export type AddTranslationMode = 'copy' | 'ai';

type LocaleSwitcherProps = {
  locales: SiteLocale[];
  currentLocale: string;
  /** The entry's translation group, the entry itself included. */
  translations: EntryTranslation[];
  /** Locale of the entry a new translation starts from. */
  sourceLocale?: string;
  /** A new entry picks its language here instead of switching. */
  onChooseNewLocale?: (locale: string) => void;
  onOpenTranslation?: (entryId: string) => void;
  onAddTranslation?: (locale: string, mode: AddTranslationMode) => void;
  /** Replaces this entry's text with a fresh AI translation, for review. */
  onRetranslate?: () => void;
  aiAvailable: boolean;
  disabled?: boolean;
};

/**
 * The entry's language in the editor's header. Its menu lists the other
 * languages: open a translation that exists, or start one that is missing.
 * Memoized: pass stable callbacks.
 */
export const LocaleSwitcher = memo(function LocaleSwitcher({
  locales,
  currentLocale,
  translations,
  sourceLocale,
  onChooseNewLocale,
  onOpenTranslation,
  onAddTranslation,
  onRetranslate,
  aiAvailable,
  disabled,
}: LocaleSwitcherProps) {
  const { t } = useTranslation('content');
  const byLocale = new Map(
    translations.map((translation) => [translation.locale, translation]),
  );
  const current = locales.find((locale) => locale.code === currentLocale);
  const sourceName = sourceLocale
    ? localeName(locales, sourceLocale)
    : undefined;

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="sm"
          className="text-muted-foreground"
          disabled={disabled}
          aria-label={t('locales.switcherLabel', {
            name: current?.name ?? currentLocale,
          })}
        >
          <Translate aria-hidden="true" />
          <span className="font-mono text-xs uppercase">{currentLocale}</span>
          <CaretDown className="size-3" aria-hidden="true" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-64">
        <DropdownMenuLabel>
          {onChooseNewLocale
            ? t('locales.newEntryLanguage')
            : t('locales.translations')}
        </DropdownMenuLabel>
        {locales.map((locale) => {
          const isCurrent = locale.code === currentLocale;
          if (onChooseNewLocale) {
            return (
              <DropdownMenuItem
                key={locale.code}
                onSelect={() => onChooseNewLocale(locale.code)}
              >
                <LocaleRow locale={locale} />
                {isCurrent && <Check className="ml-auto" aria-hidden="true" />}
              </DropdownMenuItem>
            );
          }
          const translation = byLocale.get(locale.code);
          if (translation) {
            const stage = translation.is_archived
              ? archivedStagePresentation()
              : contentStagePresentation(translation.stage_key);
            return (
              <DropdownMenuItem
                key={locale.code}
                disabled={isCurrent}
                className={cn(isCurrent && 'data-[disabled]:opacity-100')}
                onSelect={() => onOpenTranslation?.(translation.entry_id)}
              >
                <LocaleRow locale={locale} />
                <span className="ml-auto flex items-center gap-1.5 text-xs text-muted-foreground">
                  {translation.shared_fields_stale && (
                    <>
                      <span
                        className="size-1.5 rounded-full bg-warning-solid"
                        title={t('locales.staleShort')}
                        aria-hidden="true"
                      />
                      <span className="sr-only">{t('locales.staleShort')}</span>
                    </>
                  )}
                  <span
                    className={cn('size-1.5 rounded-full', stage.dotClass)}
                    aria-hidden="true"
                  />
                  {stage.label}
                  {isCurrent && <Check aria-hidden="true" />}
                </span>
              </DropdownMenuItem>
            );
          }
          if (!onAddTranslation) return null;
          return (
            <DropdownMenuSub key={locale.code}>
              <DropdownMenuSubTrigger>
                <Plus aria-hidden="true" />
                <span className="truncate">
                  {t('locales.add', { name: locale.name })}
                </span>
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                <DropdownMenuItem
                  onSelect={() => onAddTranslation(locale.code, 'copy')}
                >
                  <Copy aria-hidden="true" />
                  {t('locales.addCopy', { source: sourceName })}
                </DropdownMenuItem>
                {aiAvailable && (
                  <DropdownMenuItem
                    onSelect={() => onAddTranslation(locale.code, 'ai')}
                  >
                    <Sparkle aria-hidden="true" />
                    {t('locales.addAI', { source: sourceName })}
                  </DropdownMenuItem>
                )}
              </DropdownMenuSubContent>
            </DropdownMenuSub>
          );
        })}
        {onRetranslate && aiAvailable && translations.length > 1 && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={onRetranslate}>
              <ArrowsClockwise aria-hidden="true" />
              {t('locales.retranslate')}
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
});

function LocaleRow({ locale }: { locale: SiteLocale }) {
  return (
    <span className="flex min-w-0 items-center gap-2">
      <span className="truncate">{locale.name}</span>
      <span className="font-mono text-xs text-muted-foreground">
        {locale.code}
      </span>
    </span>
  );
}
