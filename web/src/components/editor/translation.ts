import type {
  ContentEntryDetail,
  ContentVersion,
  EntryTranslation,
  SiteLocale,
  TaxonomyTerm,
} from '@/lib/api';

/**
 * The newest version of an entry, which a translation starts from: its
 * draft, else its scheduled version, else its live one. Matches
 * entryHeadVersionID on the server.
 */
export function entryHeadVersion(
  detail: ContentEntryDetail,
): ContentVersion | null {
  return (
    detail.draft_version ??
    detail.scheduled_version ??
    detail.published_version ??
    null
  );
}

/** The head version's document, copied so edits never touch the cache. */
export function entryHeadDocument(
  detail: ContentEntryDetail,
): Record<string, unknown> {
  return structuredClone(entryHeadVersion(detail)?.document ?? {});
}

/** The head version's taxonomy terms as the editor's draft holds them. */
export function entryHeadTermIds(
  detail: ContentEntryDetail,
): Record<string, string[]> {
  const terms: Record<string, TaxonomyTerm[]> | undefined = detail.draft_version
    ? detail.draft_taxonomies
    : detail.scheduled_version
      ? detail.scheduled_taxonomies
      : detail.published_taxonomies;
  return Object.fromEntries(
    Object.entries(terms ?? {}).map(([key, list]) => [
      key,
      list.map((term) => term.id),
    ]),
  );
}

/**
 * Which entry a new translation starts from: the site default language's
 * entry of the group when it has one, else the entry being edited.
 */
export function translationSource(
  translations: EntryTranslation[],
  locales: SiteLocale[],
  currentEntryId: string,
): EntryTranslation | undefined {
  const defaultCode = locales.find((locale) => locale.is_default)?.code;
  return (
    translations.find(
      (translation) =>
        translation.locale === defaultCode && !translation.is_archived,
    ) ??
    translations.find((translation) => translation.entry_id === currentEntryId)
  );
}

/** A locale's display name, falling back to its code. */
export function localeName(locales: SiteLocale[], code: string): string {
  return locales.find((locale) => locale.code === code)?.name ?? code;
}
