import {
  formatCompact,
  formatCount,
  formatDayMonth,
  formatPercent,
} from '@/lib/format';

/**
 * An axis tick: in full below 10,000 (`2,500`) and compact from there on
 * (`12K`), so one axis never mixes the two styles.
 */
export function formatTick(value: number, max: number): string {
  return max >= 10_000 ? formatCompact(value) : formatCount(value);
}

/** Formats a local `YYYY-MM-DD` day without shifting it through UTC. */
export function formatDay(date: string): string {
  const [year, month, day] = date.split('-').map(Number);
  return formatDayMonth(new Date(year, month - 1, day));
}

/** A step of 1, 2, 2.5 or 5 times a power of ten that is at least `rough`. */
function niceStep(rough: number): number {
  const power = 10 ** Math.floor(Math.log10(rough));
  const fraction = rough / power;
  const nice =
    fraction <= 1
      ? 1
      : fraction <= 2
        ? 2
        : fraction <= 2.5
          ? 2.5
          : fraction <= 5
            ? 5
            : 10;
  return nice * power;
}

/**
 * Round ticks from zero that cover `max` in at most `count` steps. Counts are
 * whole numbers, so a step is never below one.
 */
export function niceTicks(max: number, count = 4): number[] {
  if (max <= 0) return [0, 1];
  let step = Math.max(1, niceStep(max / count));
  // Counts are whole numbers, so a 2.5 step becomes 5 rather than 7.5 ticks.
  if (!Number.isInteger(step)) step = Math.ceil(step / 5) * 5;
  const top = Math.ceil(max / step) * step;
  const ticks: number[] = [];
  for (let value = 0; value <= top + step / 2; value += step) ticks.push(value);
  return ticks;
}

/** A share as a percentage with one decimal, or `—` when there is no total. */
export function formatShare(part: number, total: number): string {
  return total > 0 ? formatPercent(part / total) : '—';
}
