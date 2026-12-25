import { cn } from '@/lib/utils';

/**
 * A small trend line for a stat tile: a 2px line over a 10% wash of the same
 * colour, ending in a dot. It is decorative, because the tile's number and the
 * full chart elsewhere on the page carry the values.
 */
export function Sparkline({
  values,
  color,
  className,
}: {
  values: number[];
  /** A CSS colour, such as `var(--color-chart-1)`. */
  color: string;
  className?: string;
}) {
  if (values.length < 2) return null;
  const max = Math.max(1, ...values);
  // Keep the line clear of the frame so the 2px stroke and dot are not cut.
  const y = (value: number) => 2 + (1 - value / max) * 28;
  const x = (index: number) => (index / (values.length - 1)) * 100;
  const line = values
    .map((value, index) => `${index === 0 ? 'M' : 'L'}${x(index)},${y(value)}`)
    .join(' ');
  const last = values[values.length - 1];

  return (
    <div aria-hidden className={cn('relative h-8 w-24 shrink-0', className)}>
      <svg
        aria-hidden
        className="absolute inset-0 size-full overflow-visible"
        viewBox="0 0 100 32"
        preserveAspectRatio="none"
      >
        <path d={`${line} L100,32 L0,32 Z`} fill={color} fillOpacity={0.12} />
        <path
          d={line}
          fill="none"
          stroke={color}
          strokeWidth={2}
          strokeLinejoin="round"
          strokeLinecap="round"
          vectorEffect="non-scaling-stroke"
        />
      </svg>
      <span
        className="absolute right-0 size-2 translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-card"
        style={{ top: `${(y(last) / 32) * 100}%`, backgroundColor: color }}
      />
    </div>
  );
}
