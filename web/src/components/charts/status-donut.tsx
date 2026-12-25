import { useId } from 'react';
import { formatCount } from '@/lib/format';
import { cn } from '@/lib/utils';

export type DonutSegment = {
  stage: string;
  label: string;
  value: number;
  color: string;
};

/** The adjacent legend exposes the same counts and controls to keyboard users. */
export function StatusDonut({
  segments,
  total,
  label,
  active,
  onActive,
  className,
}: {
  segments: DonutSegment[];
  total: number;
  label: string;
  active?: string;
  onActive: (stage?: string) => void;
  /** Sets the ring's size; the drawing scales with it. */
  className?: string;
}) {
  const patternId = useId();
  const current = segments.find((segment) => segment.stage === active);
  const slices = segments.filter((segment) => segment.value > 0);
  let offset = 0;
  return (
    <div
      aria-hidden
      className={cn('relative mx-auto size-40 shrink-0', className)}
      onPointerLeave={() => onActive()}
    >
      <svg aria-hidden="true" viewBox="0 0 160 160" className="size-full">
        <defs>
          <pattern
            id={patternId}
            patternUnits="userSpaceOnUse"
            width="5"
            height="5"
            patternTransform="rotate(-45)"
          >
            <rect width="1.5" height="5" fill="hsl(var(--card) / 0.65)" />
          </pattern>
        </defs>
        {!total && (
          <circle
            cx="80"
            cy="80"
            r="68"
            fill="none"
            stroke="currentColor"
            strokeWidth="20"
            className="text-muted"
          />
        )}
        {slices.map((segment) => {
          const length = (100 * segment.value) / total;
          const gap = slices.length === 1 ? 0 : Math.min(0.55, length * 0.25);
          const start = offset;
          offset += length;
          const hatched =
            active && (segment.stage !== active || slices.length === 1);
          const arc = {
            cx: 80,
            cy: 80,
            r: 68,
            pathLength: 100,
            strokeWidth: 20,
            strokeDasharray: `${length - gap} ${100 - length + gap}`,
            strokeDashoffset: -start - gap / 2,
            transform: 'rotate(-90 80 80)',
            fill: 'none',
          };
          return (
            <g
              key={segment.stage}
              onPointerEnter={() => onActive(segment.stage)}
            >
              <circle
                {...arc}
                stroke={segment.color}
                opacity={hatched ? 0.65 : 1}
              />
              {hatched && (
                <circle
                  {...arc}
                  stroke={`url(#${patternId})`}
                  pointerEvents="none"
                />
              )}
            </g>
          );
        })}
      </svg>
      <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center">
        <span className="max-w-[60%] truncate font-display text-2xl font-medium tracking-tight tabular-nums @[28rem]:text-3xl">
          {formatCount(current?.value ?? total)}
        </span>
        <span className="max-w-[55%] truncate text-xs text-muted-foreground @[28rem]:text-sm">
          {current?.label ?? label}
        </span>
      </div>
    </div>
  );
}
