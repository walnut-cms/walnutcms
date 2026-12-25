import type * as React from 'react';
import { cn } from '@/lib/utils';

/** Clamps a share to 0–1, treating NaN (an empty total) as nothing. */
function share(value: number) {
  return Number.isFinite(value) ? Math.min(1, Math.max(0, value)) : 0;
}

/**
 * A row of thin ticks, the filled share in `color` and the rest as faint
 * hairlines. It reads a ratio at a glance without the weight of a bar.
 */
export function TickMeter({
  value,
  color = 'hsl(var(--brand))',
  ticks = 44,
  className,
  ...props
}: Omit<React.ComponentProps<'div'>, 'color'> & {
  /** The filled share, 0–1. */
  value: number;
  color?: string;
  ticks?: number;
}) {
  const filled = Math.round(share(value) * ticks);
  return (
    <div
      aria-hidden
      data-slot="tick-meter"
      className={cn('flex h-[7px] items-center gap-[3px]', className)}
      {...props}
    >
      {Array.from({ length: ticks }, (_, i) => (
        <span
          key={i}
          className="h-full min-w-0 flex-1 rounded-full"
          style={{
            maxWidth: 2,
            background: i < filled ? color : 'hsl(var(--border-strong))',
          }}
        />
      ))}
    </div>
  );
}

/**
 * A share of a whole: a pale solid fill ending in a saturated cap, on a pale
 * hatched track in the same hue.
 */
export function HatchBar({
  value,
  color = 'hsl(var(--brand))',
  className,
  ...props
}: Omit<React.ComponentProps<'div'>, 'color'> & {
  /** The filled share, 0–1. */
  value: number;
  color?: string;
}) {
  const width = share(value) * 100;
  return (
    <div
      aria-hidden
      data-slot="hatch-bar"
      className={cn(
        'relative h-3 w-full overflow-hidden rounded-full',
        className,
      )}
      style={{
        background: `repeating-linear-gradient(135deg, color-mix(in srgb, ${color} 16%, transparent) 0 1.3px, color-mix(in srgb, ${color} 6%, transparent) 1.3px 5px)`,
      }}
      {...props}
    >
      {width > 0 && (
        <div
          className="absolute inset-y-0 left-0 flex justify-end rounded-full transition-[width] duration-500 ease-out"
          style={{
            width: `max(${width}%, 10px)`,
            background: `color-mix(in srgb, ${color} 55%, hsl(var(--card)))`,
          }}
        >
          <span
            className="h-full w-1.5 rounded-full"
            style={{
              background: color,
              boxShadow: `0 0 0 1.5px hsl(var(--card)), -1px 0 0 2px color-mix(in srgb, ${color} 30%, transparent)`,
            }}
          />
        </div>
      )}
    </div>
  );
}

/** A rate between 0 and 1 as a tick meter in one colour. */
export function Meter({
  value,
  color,
  className,
}: {
  value: number;
  /** A CSS colour, such as `var(--color-chart-1)`. */
  color: string;
  className?: string;
}) {
  return <TickMeter value={value} color={color} className={className} />;
}

/**
 * A small ring for a rate between 0 and 1: the filled arc in `color` and the
 * remainder in `restColor`, with a gap where they meet.
 */
export function RingMeter({
  value,
  color,
  restColor,
  className,
}: {
  value: number;
  color: string;
  restColor: string;
  className?: string;
}) {
  const size = 32;
  const stroke = 4;
  const radius = (size - stroke) / 2;
  const circumference = 2 * Math.PI * radius;
  const rate = Math.min(1, Math.max(0, value));
  // Round caps reach half the stroke past each end, so this leaves a 2px gap.
  const gap = rate > 0 && rate < 1 ? stroke + 2 : 0;
  const filled = Math.max(0, rate * circumference - gap);
  const rest = Math.max(0, (1 - rate) * circumference - gap);

  return (
    <svg
      aria-hidden
      className={cn('size-8 shrink-0 -rotate-90', className)}
      viewBox={`0 0 ${size} ${size}`}
    >
      {rest > 0 && (
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          stroke={restColor}
          strokeWidth={stroke}
          strokeLinecap="round"
          strokeDasharray={`${rest} ${circumference}`}
          strokeDashoffset={-(rate * circumference + gap / 2)}
        />
      )}
      {filled > 0 && (
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          stroke={color}
          strokeWidth={stroke}
          strokeLinecap="round"
          strokeDasharray={`${filled} ${circumference}`}
          strokeDashoffset={-gap / 2}
        />
      )}
    </svg>
  );
}
