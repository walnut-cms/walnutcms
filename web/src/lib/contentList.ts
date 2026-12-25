/**
 * A content list's filters live in its URL so a filtered view can be
 * bookmarked or linked from elsewhere (quick search, the dashboard). This is
 * the one place that knows the parameter names.
 */
export interface ContentListFilters {
  /** Title or slug search. */
  q?: string;
  /** Workflow stage key, or `archived`. Omitted means every stage. */
  stage?: string;
  /** Locale code, or `all`. Omitted means the site's default locale. */
  locale?: string;
  author?: string;
  sort?: string;
}

export type ContentListFilter = keyof ContentListFilters;

const FILTERS: readonly ContentListFilter[] = [
  'q',
  'stage',
  'locale',
  'author',
  'sort',
];

export function contentListHref(
  typeKey: string,
  filters: ContentListFilters = {},
): string {
  const query = FILTERS.flatMap((key) => {
    const value = filters[key];
    return value ? [`${key}=${encodeURIComponent(value)}`] : [];
  }).join('&');
  return `/content/${typeKey}${query ? `?${query}` : ''}`;
}
