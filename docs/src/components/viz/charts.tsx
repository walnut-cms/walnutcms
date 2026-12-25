import type { CSSProperties, ReactNode } from 'react';
import { cn } from '@/lib/cn';
import { Figure } from './flow';

export type BarRow = {
  label: string;
  value: number;
  /** Text at the bar tip. Defaults to the number. */
  display?: string;
  /** Heading for this row and the ones after it that share it. */
  group?: string;
};

function Bar({ row, max }: { row: BarRow; max: number }) {
  return (
    <li className="m-0 grid grid-cols-[var(--label)_1fr] items-center gap-3 p-0 text-xs">
      <span className="min-w-0 truncate text-(--viz-muted)">{row.label}</span>
      <span className="flex min-w-0 items-center gap-2">
        <span
          aria-hidden="true"
          className="h-3 min-w-[3px] shrink-0 rounded-r bg-(--viz-accent)"
          style={{ width: `calc((100% - 5rem) * ${row.value / max})` }}
        />
        <span className="shrink-0 font-medium text-fd-foreground tabular-nums">
          {row.display ?? row.value.toLocaleString('en-US')}
        </span>
      </span>
    </li>
  );
}

/**
 * Horizontal bars of one measure, so one colour. Every value is printed, which
 * leaves nothing for a tooltip to add.
 */
export function BarChart({
  title,
  rows,
  caption,
  labelWidth = 170,
}: {
  title: string;
  rows: BarRow[];
  caption?: ReactNode;
  labelWidth?: number;
}) {
  const max = Math.max(...rows.map((row) => row.value), 1);
  const groups = [...new Set(rows.map((row) => row.group))];
  return (
    <Figure title={title} caption={caption}>
      <div
        className={cn(
          '[--label:120px] @2xl:[--label:var(--label-wide)]',
          groups.length > 1 && 'gap-x-10 @2xl:columns-2',
        )}
        style={{ '--label-wide': `${labelWidth}px` } as CSSProperties}
      >
        {groups.map((group) => (
          <section key={group ?? 'all'} className="mb-5 break-inside-avoid last:mb-0">
            {group ? <div className="mb-2 text-xs font-medium text-fd-foreground">{group}</div> : null}
            <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {rows
                .filter((row) => row.group === group)
                .map((row) => (
                  <Bar key={row.label} row={row} max={max} />
                ))}
            </ul>
          </section>
        ))}
      </div>
    </Figure>
  );
}
