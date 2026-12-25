import type * as React from 'react';
import { TickMeter } from '@/components/charts/meter';
import { cn } from '@/lib/utils';
import { Skeleton } from './skeleton';

type StatCardProps = React.ComponentProps<'div'> & {
  label: string;
  value: React.ReactNode;
  trend?: React.ReactNode;
  loading?: boolean;
  icon?: React.ReactNode;
  /** A share, 0–1, drawn as a tick meter under the value. */
  meter?: number;
  /** The meter's colour, any CSS colour. */
  meterColor?: string;
  /** A line under the meter, such as what the share is of. */
  caption?: React.ReactNode;
};

/**
 * A KPI in one flat frame: the label (with an optional glyph), the number,
 * then an optional tick meter and caption. Small tiles stay flat; only
 * headed cards use the shell-and-well.
 */
function StatCard({
  className,
  label,
  value,
  trend,
  loading,
  icon,
  meter,
  meterColor,
  caption,
  ...props
}: StatCardProps) {
  return (
    <div
      data-slot="stat-card"
      className={cn(
        'flex min-w-0 flex-col gap-3 rounded-xl border border-border bg-card px-4 py-3.5',
        className,
      )}
      {...props}
    >
      <div className="flex items-center gap-2 text-[13px] font-medium text-muted-foreground [&_svg]:size-4 [&_svg]:shrink-0">
        {icon}
        <span className="truncate">{label}</span>
      </div>
      <div className="flex items-end justify-between gap-3">
        <div className="font-display text-xl font-medium tracking-[-0.02em]">
          {loading ? <Skeleton className="h-7 w-14" /> : value}
        </div>
        {trend}
      </div>
      {meter !== undefined && (
        <TickMeter value={loading ? 0 : meter} color={meterColor} />
      )}
      {caption && (
        <div className="mt-auto truncate text-xs text-muted-foreground">
          {caption}
        </div>
      )}
    </div>
  );
}

export { StatCard };
