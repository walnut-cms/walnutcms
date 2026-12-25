import { formatLocale } from './format';

/**
 * BCP 47 codes as the server accepts them (models.LocaleCodePattern): a
 * language, then an optional script and region, such as `en`, `pt-BR`,
 * `zh-Hant` or `es-419`.
 */
export const LOCALE_CODE_PATTERN =
  /^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$/;

/** Codes offered as suggestions when adding a language to a site. */
export const COMMON_LOCALE_CODES = [
  'ar',
  'bn',
  'cs',
  'da',
  'de',
  'el',
  'en',
  'en-GB',
  'en-US',
  'es',
  'es-MX',
  'fa',
  'fi',
  'fr',
  'fr-CA',
  'he',
  'hi',
  'hu',
  'id',
  'it',
  'ja',
  'ko',
  'ms',
  'nb',
  'nl',
  'pl',
  'pt',
  'pt-BR',
  'ro',
  'ru',
  'sv',
  'sw',
  'ta',
  'th',
  'tr',
  'uk',
  'ur',
  'vi',
  'zh-Hans',
  'zh-Hant',
] as const;

const displayNames = new Map<string, Intl.DisplayNames>();

/**
 * The name of a language in the dashboard's language, such as "French" for
 * `fr`, or undefined when the code is not one Intl knows.
 */
export function languageDisplayName(code: string): string | undefined {
  const trimmed = code.trim();
  if (!LOCALE_CODE_PATTERN.test(trimmed)) return undefined;
  const locale = formatLocale();
  let names = displayNames.get(locale);
  if (!names) {
    names = new Intl.DisplayNames([locale], {
      type: 'language',
      fallback: 'none',
    });
    displayNames.set(locale, names);
  }
  try {
    return names.of(trimmed) ?? undefined;
  } catch {
    return undefined;
  }
}
