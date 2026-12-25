import { Skeleton } from '@/components/ui/skeleton';
import { formatCount } from '@/lib/format';
import { HatchBar } from './meter';
import { formatShare } from './scale';

export type BarListItem = {
  key: string;
  label: string;
  value: number;
};

/**
 * Ranked horizontal bars for one measure. Every bar wears the same colour, as
 * the length already shows the ranking; the count and its share of the listed
 * total are printed beside each label.
 */
export function BarList({
  items,
  color,
  empty,
  loading,
}: {
  items: BarListItem[];
  /** A CSS colour, such as `var(--color-chart-1)`. */
  color: string;
  empty: string;
  loading?: boolean;
}) {
  if (loading) return <Skeleton className="h-28 w-full rounded-lg" />;
  if (items.length === 0)
    return <p className="py-2 text-sm text-muted-foreground">{empty}</p>;
  const max = Math.max(1, ...items.map((item) => item.value));
  const total = items.reduce((sum, item) => sum + item.value, 0);

  return (
    <ul className="space-y-3">
      {items.map((item) => (
        <li key={item.key || '_'} className="space-y-1.5">
          <div className="flex items-baseline justify-between gap-3 text-sm">
            <span className="min-w-0 truncate">{item.label}</span>
            <span className="shrink-0">
              <span className="font-medium">{formatCount(item.value)}</span>
              <span className="ml-2 inline-block w-12 text-right text-xs text-muted-foreground">
                {formatShare(item.value, total)}
              </span>
            </span>
          </div>
          <HatchBar value={item.value / max} color={color} className="h-2.5" />
        </li>
      ))}
    </ul>
  );
}
