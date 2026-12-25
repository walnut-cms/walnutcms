/**
 * Languages the dashboard ships. Keep in step with services.DashboardLocales
 * on the server, which validates a user's saved language against the same
 * codes. `intl` is the locale dates and numbers are formatted with.
 */
export const UI_LOCALES = [
  { code: 'en', name: 'English', intl: 'en-GB', dir: 'ltr' },
] as const;

export type UILocale = (typeof UI_LOCALES)[number]['code'];

export const DEFAULT_UI_LOCALE: UILocale = 'en';

/**
 * A development-only language: English with accented, padded text. Strings
 * that show up unaccented in it were never moved into a catalog.
 */
export const PSEUDO_LOCALE = 'en-XA';

/** Whether the pseudo-locale is offered: never in production builds. */
export const PSEUDO_LOCALE_ENABLED = import.meta.env.DEV;

/** Every language code i18next may switch to in this build. */
export function supportedLanguages(): string[] {
  const codes: string[] = UI_LOCALES.map((locale) => locale.code);
  return PSEUDO_LOCALE_ENABLED ? [...codes, PSEUDO_LOCALE] : codes;
}

/** The shipped language for a code, or the default when it is unknown. */
export function resolveUILocale(code: string | null | undefined) {
  if (code === PSEUDO_LOCALE && PSEUDO_LOCALE_ENABLED) {
    return { code: PSEUDO_LOCALE, name: 'Pseudo', intl: 'en-GB', dir: 'ltr' };
  }
  return (
    UI_LOCALES.find((locale) => locale.code === code) ??
    UI_LOCALES.find((locale) => locale.code === DEFAULT_UI_LOCALE) ??
    UI_LOCALES[0]
  );
}

/**
 * The language to show before anyone signs in: the browser's first
 * preference the dashboard ships, matched on the primary subtag.
 */
export function browserUILocale(): string {
  const preferences =
    typeof navigator === 'undefined' ? [] : (navigator.languages ?? []);
  for (const preference of preferences) {
    const primary = preference.toLowerCase().split('-')[0];
    const match = UI_LOCALES.find((locale) => locale.code === primary);
    if (match) return match.code;
  }
  return DEFAULT_UI_LOCALE;
}

const STORAGE_KEY = 'walnut:ui-locale';

/** The language last shown on this browser, for the sign-in page. */
export function storedUILocale(): string | null {
  try {
    return localStorage.getItem(STORAGE_KEY);
  } catch {
    return null;
  }
}

export function rememberUILocale(code: string) {
  try {
    localStorage.setItem(STORAGE_KEY, code);
  } catch {
    // Without storage the sign-in page uses the browser's language.
  }
}
