import { i18n } from '@/i18n';
import { resolveUILocale } from '@/i18n/locales';

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB'];

/**
 * Turns a stored token such as `super_admin` or `in-review` into a sentence-case
 * label (`Super admin`, `In review`). Labels are sentence case everywhere, so use
 * this rather than CSS `capitalize`, which title-cases every word.
 */
export function sentenceCase(value: string): string {
  const text = value.replace(/[_-]+/g, ' ').replace(/\s+/g, ' ').trim();
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/**
 * The locale dates and numbers are formatted in: the dashboard language's
 * Intl locale, so every value reads the same way across the dashboard.
 */
export function formatLocale(): string {
  return resolveUILocale(i18n.language).intl;
}

// Intl formatters are costly to build, so each is made once per locale.
type CachedFormatter =
  | Intl.DateTimeFormat
  | Intl.NumberFormat
  | Intl.ListFormat;

const formatters = new Map<string, CachedFormatter>();

function cached<T extends CachedFormatter>(
  name: string,
  build: (locale: string) => T,
): T {
  const locale = formatLocale();
  const key = `${name}:${locale}`;
  let formatter = formatters.get(key) as T | undefined;
  if (!formatter) {
    formatter = build(locale);
    formatters.set(key, formatter);
  }
  return formatter;
}

/** Locale-grouped number, e.g. `12,480`. */
export function formatCount(value: number): string {
  return cached('count', (locale) => new Intl.NumberFormat(locale)).format(
    value,
  );
}

/** Compact number, e.g. `12K` or `1.5M`. */
export function formatCompact(value: number): string {
  return cached(
    'compact',
    (locale) =>
      new Intl.NumberFormat(locale, {
        notation: 'compact',
        maximumFractionDigits: 1,
      }),
  ).format(value);
}

/** A ratio as a percentage with one decimal, e.g. `42.5%`. */
export function formatPercent(ratio: number): string {
  return cached(
    'percent1',
    (locale) =>
      new Intl.NumberFormat(locale, {
        style: 'percent',
        minimumFractionDigits: 1,
        maximumFractionDigits: 1,
      }),
  ).format(ratio);
}

/** A list joined the locale's way, e.g. `bucket, region and secret key`. */
export function formatList(items: readonly string[]): string {
  return cached(
    'list',
    (locale) => new Intl.ListFormat(locale, { type: 'conjunction' }),
  ).format(items);
}

/** Human-readable size, e.g. `512 B`, `1.5 KB`, `2.0 GB`. */
export function formatBytes(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }
  const digits = unit === 0 ? 0 : 1;
  const number = cached(
    `bytes${digits}`,
    (locale) =>
      new Intl.NumberFormat(locale, {
        minimumFractionDigits: digits,
        maximumFractionDigits: digits,
      }),
  ).format(value);
  return `${number} ${BYTE_UNITS[unit]}`;
}

const SHORT_DURATION_UNITS = [
  ['day', 86_400],
  ['hour', 3600],
  ['minute', 60],
] as const;

/**
 * A whole duration in its largest exact unit, narrow style, e.g. `90s`,
 * `10m`, `1h` or `1d` in English.
 */
export function formatShortDuration(seconds: number): string {
  let unit: 'day' | 'hour' | 'minute' | 'second' = 'second';
  let value = seconds;
  for (const [name, size] of SHORT_DURATION_UNITS) {
    if (seconds % size === 0) {
      unit = name;
      value = seconds / size;
      break;
    }
  }
  return cached(
    `duration-${unit}`,
    (locale) =>
      new Intl.NumberFormat(locale, {
        style: 'unit',
        unit,
        unitDisplay: 'narrow',
      }),
  ).format(value);
}

function parseDate(value?: string | Date | null): Date | null {
  if (!value) return null;
  const date = value instanceof Date ? value : new Date(value);
  return Number.isNaN(date.getTime()) ? null : date;
}

const dateTimeFormat = () =>
  cached(
    'datetime',
    (locale) =>
      new Intl.DateTimeFormat(locale, {
        day: 'numeric',
        month: 'short',
        year: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        hourCycle: 'h23',
      }),
  );

/** Date and time, e.g. `3 Oct 2026, 17:43`, or `fallback` when absent. */
export function formatDateTime(
  value?: string | Date | null,
  fallback = '—',
): string {
  const date = parseDate(value);
  return date ? dateTimeFormat().format(date) : fallback;
}

/** Date only, e.g. `3 Oct 2026`, or `fallback` when absent. */
export function formatDate(
  value?: string | Date | null,
  fallback = '—',
): string {
  const date = parseDate(value);
  return date
    ? cached(
        'date',
        (locale) =>
          new Intl.DateTimeFormat(locale, {
            day: 'numeric',
            month: 'short',
            year: 'numeric',
          }),
      ).format(date)
    : fallback;
}

/** Day and month without the year, e.g. `3 Oct`. */
export function formatDayMonth(value?: string | Date | null, fallback = '—') {
  const date = parseDate(value);
  return date
    ? cached(
        'daymonth',
        (locale) =>
          new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'short' }),
      ).format(date)
    : fallback;
}

/** Hours and minutes on a 24-hour clock, e.g. `17:43`. */
export function formatClock(value?: string | Date | null, fallback = '—') {
  const date = parseDate(value);
  return date
    ? cached(
        'clock',
        (locale) =>
          new Intl.DateTimeFormat(locale, {
            hour: '2-digit',
            minute: '2-digit',
            hourCycle: 'h23',
          }),
      ).format(date)
    : fallback;
}

/** A long date for prose, e.g. `3 October 2026`. */
export function formatLongDate(value?: string | Date | null, fallback = '—') {
  const date = parseDate(value);
  return date
    ? cached(
        'longdate',
        (locale) => new Intl.DateTimeFormat(locale, { dateStyle: 'long' }),
      ).format(date)
    : fallback;
}

/** A long date and time for prose, e.g. `3 October 2026 at 17:43`. */
export function formatLongDateTime(
  value?: string | Date | null,
  fallback = '—',
) {
  const date = parseDate(value);
  return date
    ? cached(
        'longdatetime',
        (locale) =>
          new Intl.DateTimeFormat(locale, {
            dateStyle: 'long',
            timeStyle: 'short',
          }),
      ).format(date)
    : fallback;
}

const RELATIVE_UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ['year', 365 * 24 * 60 * 60],
  ['month', 30 * 24 * 60 * 60],
  ['week', 7 * 24 * 60 * 60],
  ['day', 24 * 60 * 60],
  ['hour', 60 * 60],
  ['minute', 60],
];

const relativeFormats = new Map<string, Intl.RelativeTimeFormat>();

/**
 * Relative time, e.g. `3 days ago`, for activity feeds. Tables and records use
 * formatDate or formatDateTime, so a value reads the same wherever it appears.
 */
export function formatRelativeTime(
  value?: string | Date | null,
  fallback = '—',
  now: Date = new Date(),
): string {
  const date = parseDate(value);
  if (!date) return fallback;
  const locale = formatLocale();
  let relative = relativeFormats.get(locale);
  if (!relative) {
    relative = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' });
    relativeFormats.set(locale, relative);
  }
  const seconds = Math.round((date.getTime() - now.getTime()) / 1000);
  for (const [unit, size] of RELATIVE_UNITS) {
    if (Math.abs(seconds) >= size) {
      return relative.format(Math.trunc(seconds / size), unit);
    }
  }
  return relative.format(0, 'second');
}

/** Locale time for an ISO timestamp, or `fallback` when absent. */
export function formatTime(value?: string | null, fallback = '—'): string {
  const date = parseDate(value);
  return date
    ? cached(
        'time',
        (locale) =>
          new Intl.DateTimeFormat(locale, {
            hour: 'numeric',
            minute: '2-digit',
            second: '2-digit',
          }),
      ).format(date)
    : fallback;
}

const BROWSERS: [RegExp, string][] = [
  [/\bEdg(?:e|A|iOS)?\/(\d+)/, 'Edge'],
  [/\bOPR\/(\d+)/, 'Opera'],
  [/\bFirefox\/(\d+)/, 'Firefox'],
  [/\bHeadlessChrome\/(\d+)/, 'Headless Chrome'],
  [/\b(?:Chrome|CriOS)\/(\d+)/, 'Chrome'],
  [/\bVersion\/(\d+).*\bSafari\//, 'Safari'],
];

const OPERATING_SYSTEMS: [RegExp, string][] = [
  [/\bWindows\b/, 'Windows'],
  [/\b(?:iPhone|iPod)\b/, 'iPhone'],
  [/\biPad\b/, 'iPad'],
  [/\bAndroid\b/, 'Android'],
  [/\bMac OS X\b/, 'macOS'],
  [/\bCrOS\b/, 'ChromeOS'],
  [/\bLinux\b/, 'Linux'],
];

/**
 * Reads a browser user agent as `Chrome 156 on Windows`. Anything that is not a
 * recognisable user agent, such as a device name, is returned unchanged.
 */
export function formatDeviceName(userAgent?: string | null): string {
  const value = userAgent?.trim();
  if (!value) return i18n.t('device.unknown');
  const browser = BROWSERS.flatMap(([pattern, name]) => {
    const match = value.match(pattern);
    return match ? [`${name} ${match[1]}`] : [];
  })[0];
  if (!browser) return value;
  const system = OPERATING_SYSTEMS.find(([pattern]) =>
    pattern.test(value),
  )?.[1];
  return system ? i18n.t('device.browserOn', { browser, system }) : browser;
}

/** The local calendar day as `2026-01-31`, the form date fields are stored in. */
export function localDateString(date: Date): string {
  const pad = (value: number) => value.toString().padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

export function isToday(date: Date): boolean {
  return date.toDateString() === new Date().toDateString();
}
