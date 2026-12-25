import type { LucideIcon } from 'lucide-react';
import { type ReactNode, useId } from 'react';
import { cn } from '@/lib/cn';

/**
 * accent is anything that is part of WalnutCMS and neutral is anything outside
 * it. The rest are states: the default workflow's stages, and refusals.
 */
export type Tone = 'accent' | 'neutral' | 'draft' | 'review' | 'scheduled' | 'published' | 'danger';

export type Point = [x: number, y: number];

export type FlowNode = {
  id: string;
  x: number;
  y: number;
  w: number;
  h: number;
  title: string;
  sub?: string;
  /**
   * Rows under the title, for a box that lists what it holds. The title then
   * sits at the top. A row starting with "> " belongs to the row above it.
   */
  rows?: string[];
  icon: LucideIcon;
  tone: Tone;
  /** Set the sub line or rows in the code font (routes, table names). */
  mono?: boolean;
  /** Tint the whole box, for an outcome rather than a part. */
  tinted?: boolean;
};

export type FlowEdge = {
  from?: string;
  to?: string;
  /** Explicit route. Overrides automatic routing between from and to. */
  points?: Point[];
  label?: string;
  /** Middle of the line the label sits on. Defaults to the longest segment. */
  labelAt?: Point;
  /** Put the label under a horizontal line instead of above it. */
  labelBelow?: boolean;
};

export type FlowRegion = {
  x: number;
  y: number;
  w: number;
  h: number;
  label: string;
  tone?: Tone;
};

export type LegendItem = { tone: Tone; label: string };

const toneVar = (tone: Tone) => `var(--viz-${tone})`;
const tileFill = (tone: Tone) => `color-mix(in srgb, ${toneVar(tone)} 13%, var(--viz-node))`;

export function IconTile({ icon: Icon, tone, small }: { icon: LucideIcon; tone: Tone; small?: boolean }) {
  return (
    <span
      aria-hidden="true"
      className={cn('grid shrink-0 place-items-center', small ? 'size-7 rounded-md' : 'size-9 rounded-lg')}
      style={{ background: tileFill(tone), color: toneVar(tone) }}
    >
      <Icon className={small ? 'size-3.5' : 'size-4'} />
    </span>
  );
}

function Legend({ items }: { items: LegendItem[] }) {
  return (
    <ul className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1.5 p-0">
      {items.map((item) => (
        <li key={item.label} className="m-0 flex items-center gap-1.5 p-0">
          <span aria-hidden="true" className="size-2.5 rounded-[3px]" style={{ background: toneVar(item.tone) }} />
          {item.label}
        </li>
      ))}
    </ul>
  );
}

export function Figure({
  title,
  aside,
  caption,
  legend,
  children,
}: {
  title: string;
  /**
   * The content in Markdown, for the copy of the page that AI tools read. Only for
   * a figure drawn by hand: the shared diagrams and charts are written out from
   * their props.
   */
  text?: string;
  aside?: ReactNode;
  caption?: ReactNode;
  legend?: LegendItem[];
  children: ReactNode;
}) {
  return (
    <figure className="not-prose @container my-6 rounded-xl border bg-fd-card p-4 @2xl:p-5">
      <div className="mb-4 flex items-center justify-between gap-4 text-sm font-medium text-fd-foreground">
        {title}
        {aside}
      </div>
      {children}
      {legend || caption ? (
        <figcaption className="mt-4 flex flex-col gap-2 text-xs leading-relaxed text-(--viz-muted)">
          {legend ? <Legend items={legend} /> : null}
          {caption ? <div className="max-w-[80ch]">{caption}</div> : null}
        </figcaption>
      ) : null}
    </figure>
  );
}

function autoRoute(from: FlowNode, to: FlowNode): Point[] {
  const leftToRight = to.x >= from.x + from.w;
  if (leftToRight || from.x >= to.x + to.w) {
    const start: Point = [leftToRight ? from.x + from.w : from.x, from.y + from.h / 2];
    const end: Point = [leftToRight ? to.x : to.x + to.w, to.y + to.h / 2];
    if (start[1] === end[1]) return [start, end];
    const midX = (start[0] + end[0]) / 2;
    return [start, [midX, start[1]], [midX, end[1]], end];
  }
  const downward = to.y >= from.y + from.h;
  const start: Point = [from.x + from.w / 2, downward ? from.y + from.h : from.y];
  const end: Point = [to.x + to.w / 2, downward ? to.y : to.y + to.h];
  if (start[0] === end[0]) return [start, end];
  const midY = (start[1] + end[1]) / 2;
  return [start, [start[0], midY], [end[0], midY], end];
}

const distance = (a: Point, b: Point) => Math.hypot(b[0] - a[0], b[1] - a[1]);

function towards(a: Point, b: Point, length: number): Point {
  const ratio = length / distance(a, b);
  return [a[0] + (b[0] - a[0]) * ratio, a[1] + (b[1] - a[1]) * ratio];
}

function roundedPath(points: Point[], radius = 10): string {
  const [first, ...rest] = points;
  return rest.reduce((path, point, index) => {
    const next = rest[index + 1];
    if (!next) return `${path} L ${point.join(' ')}`;
    const previous = index === 0 ? first : rest[index - 1];
    const r = Math.min(radius, distance(previous, point) / 2, distance(point, next) / 2);
    const entry = towards(point, previous, r);
    const exit = towards(point, next, r);
    return `${path} L ${entry.join(' ')} Q ${point.join(' ')} ${exit.join(' ')}`;
  }, `M ${first.join(' ')}`);
}

function longestSegment(points: Point[]): [Point, Point] {
  let best: [Point, Point] = [points[0], points[1]];
  for (let index = 1; index < points.length - 1; index += 1) {
    if (distance(points[index], points[index + 1]) > distance(...best)) best = [points[index], points[index + 1]];
  }
  return best;
}

function EdgeLabel({ edge, points }: { edge: FlowEdge; points: Point[] }) {
  if (!edge.label) return null;
  const [start, end] = longestSegment(points);
  const [x, y] = edge.labelAt ?? [(start[0] + end[0]) / 2, (start[1] + end[1]) / 2];
  // A label sits beside its line, never on it, so the line stays whole.
  const vertical = !edge.labelAt && start[0] === end[0];
  const offset = edge.labelBelow ? 15 : -7;
  return (
    <text
      data-edge-label
      x={vertical ? x + 8 : x}
      y={vertical ? y + 4 : y + offset}
      textAnchor={vertical ? 'start' : 'middle'}
      fontSize={11}
      fill="var(--viz-muted)"
    >
      {edge.label}
    </text>
  );
}

const TILE = 26;
const PAD = 9;
const ROW = 17;

function NodeBox({ node }: { node: FlowNode }) {
  const Icon = node.icon;
  const textX = node.x + PAD + TILE + 9;
  // A box with rows is read from the top; any other is centred.
  const tileY = node.rows ? node.y + PAD : node.y + (node.h - TILE) / 2;
  const middle = tileY + TILE / 2;
  const titleY = node.sub ? middle - 4 : middle + 4.5;
  const firstRowY = tileY + TILE + 17;
  return (
    <g data-node={node.id}>
      <rect
        x={node.x}
        y={node.y}
        width={node.w}
        height={node.h}
        rx={10}
        fill={node.tinted ? `color-mix(in srgb, ${toneVar(node.tone)} 9%, var(--viz-node))` : 'var(--viz-node)'}
        stroke={
          node.tinted ? `color-mix(in srgb, ${toneVar(node.tone)} 45%, var(--viz-node))` : 'var(--viz-node-border)'
        }
      />
      <rect x={node.x + PAD} y={tileY} width={TILE} height={TILE} rx={7} fill={tileFill(node.tone)} />
      <Icon
        x={node.x + PAD + (TILE - 14) / 2}
        y={tileY + (TILE - 14) / 2}
        width={14}
        height={14}
        style={{ color: toneVar(node.tone) }}
      />
      <text x={textX} y={titleY} fontSize={13} fontWeight={550} className="fill-fd-foreground">
        {node.title}
      </text>
      {node.sub ? (
        <text
          x={textX}
          y={middle + 11.5}
          fontSize={node.mono ? 10.5 : 11.5}
          fill="var(--viz-muted)"
          className={node.mono ? 'font-mono' : undefined}
        >
          {node.sub}
        </text>
      ) : null}
      {node.rows?.map((row, index) => {
        const child = row.startsWith('> ');
        const y = firstRowY + index * ROW;
        const x = node.x + PAD + 3;
        return (
          <g key={row}>
            {child ? (
              <path
                d={`M ${x + 3} ${y - 11} V ${y - 4} H ${x + 9}`}
                fill="none"
                stroke="var(--viz-edge)"
                strokeLinejoin="round"
              />
            ) : null}
            <text
              x={child ? x + 14 : x}
              y={y}
              fontSize={node.mono ? 11 : 11.5}
              fill="var(--viz-muted)"
              className={node.mono ? 'font-mono' : undefined}
            >
              {child ? row.slice(2) : row}
            </text>
          </g>
        );
      })}
    </g>
  );
}

/**
 * Boxes and arrows, drawn at the width the docs column has on a desktop, so text
 * is not scaled. A phone scrolls it sideways rather than shrinking the text.
 */
export function Flow({
  title,
  description,
  height,
  nodes,
  edges,
  regions = [],
  legend,
  caption,
}: {
  title: string;
  /** Text alternative. State what the picture shows, not how it looks. */
  description: string;
  height: number;
  nodes: FlowNode[];
  edges: FlowEdge[];
  regions?: FlowRegion[];
  legend?: LegendItem[];
  caption?: ReactNode;
}) {
  const id = useId().replace(/[^a-zA-Z0-9]/g, '');
  const byId = new Map(nodes.map((node) => [node.id, node]));

  const routed = edges.map((edge) => {
    if (edge.points) return { edge, points: edge.points };
    const from = edge.from ? byId.get(edge.from) : undefined;
    const to = edge.to ? byId.get(edge.to) : undefined;
    if (!from || !to) {
      throw new Error(`Diagram "${title}" has an edge with an unknown node: ${edge.from} -> ${edge.to}`);
    }
    return { edge, points: autoRoute(from, to) };
  });

  return (
    <Figure title={title} legend={legend} caption={caption}>
      <div className="overflow-x-auto">
        <svg
          data-diagram={title}
          role="img"
          aria-labelledby={`${id}-title ${id}-desc`}
          viewBox={`-1 -1 ${FLOW_WIDTH + 2} ${height + 2}`}
          className="block h-auto w-full min-w-[720px]"
        >
          <title id={`${id}-title`}>{title}</title>
          <desc id={`${id}-desc`}>{description}</desc>
          <defs>
            <marker
              id={`${id}-arrow`}
              viewBox="0 0 8 8"
              refX="7"
              refY="4"
              markerUnits="userSpaceOnUse"
              markerWidth="8"
              markerHeight="8"
              orient="auto"
            >
              <path d="M 0.5 0.5 L 7.5 4 L 0.5 7.5 z" fill="var(--viz-edge)" />
            </marker>
          </defs>

          {regions.map((region) => (
            <g key={region.label}>
              <rect
                x={region.x}
                y={region.y}
                width={region.w}
                height={region.h}
                rx={14}
                fill={
                  region.tone
                    ? `color-mix(in srgb, ${toneVar(region.tone)} 9%, transparent)`
                    : 'var(--viz-region)'
                }
              />
              <text x={region.x + 14} y={region.y + 21} fontSize={12} fontWeight={550} className="fill-fd-foreground">
                {region.label}
              </text>
            </g>
          ))}

          {routed.map(({ points }, index) => (
            <path
              key={`edge-${index}`}
              d={roundedPath(points)}
              fill="none"
              stroke="var(--viz-edge)"
              strokeWidth={1.25}
              markerEnd={`url(#${id}-arrow)`}
            />
          ))}

          {nodes.map((node) => (
            <NodeBox key={node.id} node={node} />
          ))}

          {routed.map(({ edge, points }, index) => (
            <EdgeLabel key={`label-${index}`} edge={edge} points={points} />
          ))}
        </svg>
      </div>
    </Figure>
  );
}

export const FLOW_WIDTH = 780;

export type PipelineStep = {
  title: string;
  sub: string;
  icon: LucideIcon;
  tone?: Tone;
  /** Names the stretch of steps that starts here. */
  phase?: string;
};

/**
 * A linear process. Unlike Flow this is HTML, so on a phone it becomes a
 * vertical list instead of scrolling. Steps are numbered because rows wrap.
 */
export function Pipeline({
  title,
  steps,
  columns = 5,
  legend,
  caption,
}: {
  title: string;
  steps: PipelineStep[];
  columns?: 4 | 5;
  legend?: LegendItem[];
  caption?: ReactNode;
}) {
  const hasPhases = steps.some((step) => step.phase);
  return (
    <Figure title={title} legend={legend} caption={caption}>
      <ol
        className={cn(
          'm-0 grid list-none grid-cols-1 p-0 @2xl:gap-y-7',
          columns === 4 ? '@2xl:grid-cols-4' : '@2xl:grid-cols-5',
        )}
      >
        {steps.map((step, index) => {
          const last = index === steps.length - 1;
          const rowEnd = last || (index + 1) % columns === 0;
          return (
            <li
              key={step.title}
              className="relative m-0 flex min-w-0 gap-3 p-0 pb-5 last:pb-0 @2xl:block @2xl:pb-0"
            >
              {hasPhases ? (
                <div className="mb-2 hidden h-4 text-xs font-medium text-(--viz-accent) @2xl:block">{step.phase}</div>
              ) : null}
              <div className="relative">
                <IconTile icon={step.icon} tone={step.tone ?? 'accent'} />
                {last ? null : (
                  <span
                    aria-hidden="true"
                    className="absolute top-11 -bottom-3 left-[17.5px] w-px bg-(--viz-edge)/60 @2xl:hidden"
                  />
                )}
                {rowEnd ? null : (
                  <span aria-hidden="true" className="absolute top-[17.5px] right-2 left-11 hidden h-px bg-(--viz-edge) @2xl:block">
                    <svg viewBox="0 0 8 8" className="absolute -top-[3.5px] -right-px size-2 fill-(--viz-edge)">
                      <path d="M 0.5 0.5 L 7.5 4 L 0.5 7.5 z" />
                    </svg>
                  </span>
                )}
              </div>
              <div className="min-w-0 @2xl:mt-3 @2xl:pr-4">
                <div className="text-[13px] leading-snug font-medium text-fd-foreground">
                  <span className="mr-1.5 font-normal text-(--viz-muted) tabular-nums">{index + 1}</span>
                  {step.title}
                </div>
                <div className="mt-1 text-xs leading-relaxed text-(--viz-muted)">{step.sub}</div>
              </div>
            </li>
          );
        })}
      </ol>
    </Figure>
  );
}
