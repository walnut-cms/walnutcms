import { Skeleton } from '@/components/ui/skeleton';
import { formatCount } from '@/lib/format';
import { formatShare } from './scale';

export type Segment = {
  key: string;
  label: string;
  value: number;
  /** A CSS colour, such as `var(--color-chart-1)`. */
  color: string;
};

/**
 * One whole split into parts: a thin bar with a 2px gap between parts, and a
 * legend that names each part with its count and share. A part at zero draws
 * nothing in the bar but stays in the legend.
 */
export function SegmentedBar({
  segments,
  label,
  empty,
  loading,
}: {
  segments: Segment[];
  /** What the bar splits, for its accessible name. */
  label: string;
  empty: string;
  loading?: boolean;
}) {
  if (loading) return <Skeleton className="h-28 w-full rounded-lg" />;
  const total = segments.reduce((sum, segment) => sum + segment.value, 0);
  if (total === 0)
    return <p className="py-2 text-sm text-muted-foreground">{empty}</p>;

  const description = segments
    .map(
      (s) =>
        `${s.label} ${formatCount(s.value)} (${formatShare(s.value, total)})`,
    )
    .join(', ');

  return (
    <div className="space-y-4">
      <div
        role="img"
        aria-label={`${label}: ${description}`}
        className="flex h-2 gap-0.5"
      >
        {segments
          .filter((segment) => segment.value > 0)
          .map((segment) => (
            <div
              key={segment.key}
              title={`${segment.label}: ${formatCount(segment.value)}`}
              className="h-full min-w-1 rounded-full"
              style={{
                flexGrow: segment.value,
                backgroundColor: segment.color,
              }}
            />
          ))}
      </div>
      <ul className="space-y-2.5">
        {segments.map((segment) => (
          <li
            key={segment.key}
            className="flex items-center justify-between gap-3 text-sm"
          >
            <span className="flex min-w-0 items-center gap-2">
              <span
                className="size-2.5 shrink-0 rounded-[3px]"
                style={{ backgroundColor: segment.color }}
              />
              <span className="truncate">{segment.label}</span>
            </span>
            <span className="shrink-0">
              <span className="font-medium">{formatCount(segment.value)}</span>
              <span className="ml-2 inline-block w-12 text-right text-xs text-muted-foreground">
                {formatShare(segment.value, total)}
              </span>
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
