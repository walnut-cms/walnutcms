import { type KeyboardEvent, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Skeleton } from '@/components/ui/skeleton';
import { formatCount } from '@/lib/format';
import { cn } from '@/lib/utils';
import { formatDay, formatTick, niceTicks } from './scale';

export type ChartSeries = {
  key: string;
  label: string;
  /** A CSS colour, such as `var(--color-chart-1)`. */
  color: string;
};

export type ColumnDatum = {
  /** A local `YYYY-MM-DD` day. */
  date: string;
  values: Record<string, number>;
};

/** The gap between touching marks, in the surface colour. */
const GAP = 2;

/** Room one date label needs, so neighbouring labels never touch. */
const X_LABEL_WIDTH = 72;

/** Days to label: every day when they fit, otherwise evenly spaced ones. */
function xTickIndexes(count: number, width: number): number[] {
  const fit = Math.max(2, Math.min(6, Math.floor(width / X_LABEL_WIDTH)));
  if (count <= fit) return Array.from({ length: count }, (_, i) => i);
  return Array.from({ length: fit }, (_, i) =>
    Math.round((i * (count - 1)) / (fit - 1)),
  );
}

/** Tracks an element's width, starting from zero until it is measured. */
function useWidth(element: HTMLElement | null): number {
  const [width, setWidth] = useState(0);
  useEffect(() => {
    if (!element) return;
    setWidth(element.clientWidth);
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => setWidth(element.clientWidth));
    observer.observe(element);
    return () => observer.disconnect();
  }, [element]);
  return width;
}

/**
 * Daily columns, stacked bottom to top in `series` order, on one count axis.
 * Hovering a day, or moving through days with the arrow keys once the chart
 * has focus, shows every series for that day. Each value is also in a table
 * for screen readers, so the tooltip never gates a number.
 */
export function ColumnChart({
  data,
  series,
  label,
  totalLabel,
  height = 180,
  loading,
}: {
  data: ColumnDatum[];
  series: ChartSeries[];
  /** What the chart shows, for its accessible name and table caption. */
  label: string;
  /** Names the stack total in the tooltip. Only stacked charts need it. */
  totalLabel?: string;
  height?: number;
  loading?: boolean;
}) {
  const { t } = useTranslation();
  const [active, setActive] = useState<number | null>(null);
  const [plot, setPlot] = useState<HTMLDivElement | null>(null);
  const plotWidth = useWidth(plot);

  if (loading) {
    return (
      <Skeleton className="w-full rounded-lg" style={{ height: height + 24 }} />
    );
  }

  const totals = data.map((datum) =>
    series.reduce((sum, s) => sum + Math.max(0, datum.values[s.key] ?? 0), 0),
  );
  const max = Math.max(0, ...totals);
  const ticks = niceTicks(max);
  const top = ticks[ticks.length - 1];
  // An empty chart keeps only its baseline, so it does not suggest a scale.
  const shownTicks = max === 0 ? [0] : ticks;
  const count = data.length;
  const dense = count > 31;
  const activeDatum = active === null ? null : data[active];

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (count === 0) return;
    const current = active ?? count - 1;
    const next =
      event.key === 'ArrowLeft'
        ? Math.max(0, current - 1)
        : event.key === 'ArrowRight'
          ? Math.min(count - 1, current + 1)
          : event.key === 'Home'
            ? 0
            : event.key === 'End'
              ? count - 1
              : null;
    if (next === null) return;
    event.preventDefault();
    setActive(next);
  }

  return (
    <figure className="m-0">
      <div className="flex gap-3">
        <div
          aria-hidden
          className="relative w-9 shrink-0 text-right text-xs text-muted-foreground"
          style={{ height }}
        >
          {shownTicks.map((tick) => (
            <span
              key={tick}
              className="absolute right-0 leading-none"
              style={{
                bottom: `${(tick / top) * 100}%`,
                transform: 'translateY(50%)',
              }}
            >
              {formatTick(tick, top)}
            </span>
          ))}
        </div>

        <div ref={setPlot} className="relative min-w-0 flex-1">
          <div
            role="img"
            aria-label={label}
            tabIndex={count > 0 ? 0 : -1}
            onKeyDown={onKeyDown}
            onFocus={() => setActive((value) => value ?? count - 1)}
            onBlur={() => setActive(null)}
            onPointerLeave={() => setActive(null)}
            className="relative rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-4 focus-visible:ring-offset-card"
            style={{ height }}
          >
            {shownTicks.map((tick) => (
              <div
                key={tick}
                aria-hidden
                className={cn(
                  'absolute inset-x-0 h-px',
                  tick === 0 ? 'bg-border-strong' : 'bg-border/70',
                )}
                style={{ bottom: `${(tick / top) * 100}%` }}
              />
            ))}

            <div className="absolute inset-0 flex items-end">
              {data.map((datum, index) => {
                const total = totals[index];
                const columnHeight = (total / top) * height;
                const parts = series
                  .map((s) => ({
                    ...s,
                    value: Math.max(0, datum.values[s.key] ?? 0),
                  }))
                  .filter((part) => part.value > 0);
                const usable = Math.max(
                  0,
                  columnHeight - GAP * (parts.length - 1),
                );
                return (
                  <div
                    key={datum.date}
                    onPointerEnter={() => setActive(index)}
                    className="flex h-full min-w-0 flex-1 items-end justify-center"
                    style={{ paddingInline: dense ? GAP / 2 : GAP * 1.5 }}
                  >
                    {/* Each day is a capsule in a pale full-height track; the
                        read day stays saturated and the rest turn hatched. */}
                    <div
                      className={cn(
                        'relative flex h-full w-full max-w-7 flex-col justify-end overflow-hidden',
                        dense ? 'rounded-[3px]' : 'rounded-full',
                        !dense && 'bg-muted dark:bg-accent',
                      )}
                    >
                      <div
                        className={cn(
                          'flex w-full flex-col-reverse overflow-hidden',
                          dense ? 'rounded-t-[3px]' : 'rounded-full',
                        )}
                        style={{ gap: GAP }}
                      >
                        {parts.map((part) => (
                          <div
                            key={part.key}
                            className="w-full transition-[opacity,filter]"
                            style={{
                              backgroundColor: part.color,
                              backgroundImage:
                                active !== null && active !== index
                                  ? 'repeating-linear-gradient(135deg, hsl(var(--card) / 0.55) 0 1.5px, transparent 1.5px 5px)'
                                  : undefined,
                              opacity:
                                active !== null && active !== index ? 0.55 : 1,
                              height: Math.max(
                                2,
                                (part.value / total) * usable,
                              ),
                            }}
                          />
                        ))}
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>

            {max === 0 && (
              <p className="absolute inset-0 flex items-center justify-center text-sm text-muted-foreground">
                {t('charts.noActivity')}
              </p>
            )}

            {activeDatum && active !== null && (
              <div
                aria-hidden
                className="pointer-events-none absolute top-0 z-10 min-w-40 rounded-xl bg-popover px-3 py-2.5 text-popover-foreground shadow-overlay"
                // Beside the day, on the side with more room, so it never
                // covers the column being read.
                style={
                  (active + 0.5) / count < 0.5
                    ? {
                        left: `calc(${((active + 0.5) / count) * 100}% + 16px)`,
                      }
                    : {
                        right: `calc(${(1 - (active + 0.5) / count) * 100}% + 16px)`,
                      }
                }
              >
                <div className="text-xs text-muted-foreground">
                  {formatDay(activeDatum.date)}
                </div>
                {totalLabel && (
                  <div className="mt-1 flex items-baseline justify-between gap-4 text-sm">
                    <span className="text-muted-foreground">{totalLabel}</span>
                    <span className="font-medium tabular-nums">
                      {formatCount(totals[active])}
                    </span>
                  </div>
                )}
                {series.map((s) => (
                  <div
                    key={s.key}
                    className="mt-1 flex items-center justify-between gap-4 text-sm"
                  >
                    <span className="flex items-center gap-2 text-muted-foreground">
                      <span
                        className="h-2.5 w-1 rounded-full"
                        style={{ backgroundColor: s.color }}
                      />
                      {s.label}
                    </span>
                    <span className="font-medium tabular-nums">
                      {formatCount(activeDatum.values[s.key] ?? 0)}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div
            aria-hidden
            className="relative mt-2 h-4 text-xs text-muted-foreground"
          >
            {xTickIndexes(count, plotWidth).map((index, position, all) => {
              // When only some days are labelled, the first and last labels
              // align to the plot edges instead of overhanging them.
              const sparse = all.length < count;
              const edge =
                sparse && position === 0
                  ? 'left'
                  : sparse && position === all.length - 1
                    ? 'right'
                    : null;
              return (
                <span
                  key={index}
                  className="absolute whitespace-nowrap"
                  style={
                    edge === 'left'
                      ? { left: 0 }
                      : edge === 'right'
                        ? { right: 0 }
                        : {
                            left: `${((index + 0.5) / count) * 100}%`,
                            transform: 'translateX(-50%)',
                          }
                  }
                >
                  {formatDay(data[index].date)}
                </span>
              );
            })}
          </div>
        </div>
      </div>

      {/* A table keeps its content height even at 1px, so a div does the
          hiding; otherwise the table stretches the page below the chart. */}
      <div className="sr-only">
        <table>
          <caption>{label}</caption>
          <thead>
            <tr>
              <th scope="col">{t('charts.day')}</th>
              {series.map((s) => (
                <th key={s.key} scope="col">
                  {s.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {data.map((datum) => (
              <tr key={datum.date}>
                <th scope="row">{formatDay(datum.date)}</th>
                {series.map((s) => (
                  <td key={s.key}>{formatCount(datum.values[s.key] ?? 0)}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </figure>
  );
}
