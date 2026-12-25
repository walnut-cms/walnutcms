import { i18n } from '@/i18n';
import { formatCount } from '@/lib/format';

const WORDS_PER_MINUTE = 200;

export function countWords(text: string): number {
  return text.match(/\S+/g)?.length ?? 0;
}

/** Minutes to read at an average pace, never less than one. */
export function readingMinutes(words: number): number {
  return Math.max(1, Math.round(words / WORDS_PER_MINUTE));
}

/** "1,240 words · 6 min read", or "0 words" for an empty document. */
export function formatReadingStats(words: number): string {
  const count = i18n.t('content:reading.words', {
    count: words,
    formatted: formatCount(words),
  });
  if (words === 0) return count;
  const minutes = readingMinutes(words);
  return i18n.t('content:reading.withTime', {
    words: count,
    time: i18n.t('content:reading.minutes', {
      count: minutes,
      formatted: formatCount(minutes),
    }),
  });
}
