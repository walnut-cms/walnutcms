import { cn } from '@/lib/utils';
import type { ChartSeries } from './column-chart';

export function ChartLegend({
  series,
  className,
}: {
  series: Pick<ChartSeries, 'key' | 'label' | 'color'>[];
  className?: string;
}) {
  return (
    <ul
      className={cn(
        'flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground',
        className,
      )}
    >
      {series.map((s) => (
        <li key={s.key} className="flex items-center gap-1.5">
          <span
            className="size-2.5 rounded-[3px]"
            style={{ backgroundColor: s.color }}
          />
          {s.label}
        </li>
      ))}
    </ul>
  );
}
