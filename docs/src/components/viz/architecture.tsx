import {
  Archive,
  Bot,
  Cog,
  Container,
  Database,
  Eye,
  Globe,
  HardDrive,
  type LucideIcon,
  Mail,
  Monitor,
  Network,
  PenLine,
  Radio,
  RefreshCw,
  Server,
  ShieldCheck,
  Sparkles,
  Webhook,
} from 'lucide-react';
import { useId } from 'react';
import { cn } from '@/lib/cn';
import { Figure, Pipeline } from './flow';

/**
 * The map is a grid of five steps by three lanes with the API Server in the
 * middle. Steps run left to right in wide columns and top to bottom in narrow
 * ones, so both views share one set of tiles and links.
 */
type Tile = { lines: readonly string[]; icon: LucideIcon; step: number; lane: number; hub?: boolean; optional?: boolean };

const tiles: readonly Tile[] = [
  { lines: ['Admin', 'Dashboard'], icon: Monitor, step: 0, lane: 0 },
  { lines: ['Websites', '& Apps'], icon: Globe, step: 0, lane: 1 },
  { lines: ['AI Apps'], icon: Bot, step: 0, lane: 2 },

  { lines: ['Updater'], icon: RefreshCw, step: 1, lane: 0, optional: true },
  { lines: ['Reverse', 'Proxy'], icon: Network, step: 1, lane: 1 },
  { lines: ['Egress', 'Proxy'], icon: ShieldCheck, step: 1, lane: 2 },

  { lines: ['Email', 'Provider'], icon: Mail, step: 2, lane: 0, optional: true },
  { lines: ['API Server'], icon: Server, step: 2, lane: 1, hub: true },
  { lines: ['Plugin', 'Runner'], icon: Container, step: 2, lane: 2 },

  { lines: ['OpenAI'], icon: Sparkles, step: 3, lane: 0, optional: true },
  { lines: ['PostgreSQL'], icon: Database, step: 3, lane: 1 },
  { lines: ['Media', 'Storage'], icon: HardDrive, step: 3, lane: 2 },

  { lines: ['Webhooks'], icon: Webhook, step: 4, lane: 0 },
  { lines: ['Worker'], icon: Cog, step: 4, lane: 1 },
  { lines: ['Backup', 'Storage'], icon: Archive, step: 4, lane: 2, optional: true },
];

/**
 * A point next to a tile: its step and lane, then how far to move from the
 * centre along each. 0 stays, 1 is the tile's edge, 2 the middle of the gap.
 */
type Stop = readonly [step: number, lane: number, alongSteps: number, alongLanes: number];
type Link = { stops: readonly Stop[]; arrow?: 'end' | 'both'; optional?: boolean };

const links: readonly Link[] = [
  // Every client comes in through the reverse proxy.
  { stops: [[0, 0, 1, 0], [0, 0, 2, 0], [0, 2, 2, 0], [0, 2, 1, 0]] },
  { stops: [[0, 1, 1, 0], [1, 1, -1, 0]], arrow: 'end' },
  { stops: [[1, 1, 1, 0], [2, 1, -1, 0]], arrow: 'end' },
  // API Server to the updater, the email provider and OpenAI.
  { stops: [[2, 1, 0, -1], [2, 0, 0, 1]], arrow: 'end', optional: true },
  { stops: [[2, 1, 0, -2], [1, 1, 0, -2], [1, 0, 0, 1]], arrow: 'end', optional: true },
  { stops: [[2, 1, 0, -2], [3, 1, 0, -2], [3, 0, 0, 1]], arrow: 'end', optional: true },
  // Plugins reach the API, and the internet only through the egress proxy.
  { stops: [[2, 1, 0, 1], [2, 2, 0, -1]], arrow: 'both' },
  { stops: [[2, 2, -1, 0], [1, 2, 1, 0]], arrow: 'end' },
  // The API Server and the worker share the database and media.
  { stops: [[2, 1, 1, 0], [3, 1, -1, 0]], arrow: 'both' },
  { stops: [[2, 1, 2, 0], [2, 2, 2, 0], [3, 2, -1, 0]], arrow: 'end' },
  { stops: [[3, 1, 1, 0], [4, 1, -1, 0]], arrow: 'both' },
  { stops: [[3, 1, 2, 0], [3, 2, 2, 0], [3, 2, 1, 0]], arrow: 'end' },
  // Worker output. Restores read backups back.
  { stops: [[4, 1, 0, -1], [4, 0, 0, 1]], arrow: 'end' },
  { stops: [[4, 1, 0, 1], [4, 2, 0, -1]], arrow: 'both', optional: true },
];

type Layout = { vertical: boolean; w: number; h: number; gapX: number; gapY: number; icon: number; font: number };

const wide: Layout = { vertical: false, w: 116, h: 90, gapX: 52, gapY: 44, icon: 28, font: 12.5 };
const narrow: Layout = { vertical: true, w: 86, h: 78, gapX: 26, gapY: 34, icon: 24, font: 11.5 };

/** Space between an arrowhead and the tile it points at. */
const CLEARANCE = 4;
const DASH = '4 3';

const tint = (percent: number, base: string) => `color-mix(in srgb, var(--viz-accent) ${percent}%, var(${base}))`;

const description =
  'The admin dashboard, websites and apps, and AI apps reach the API server through a reverse proxy. The API server and the worker share PostgreSQL and media storage. The plugin runner works with the API server and reaches the internet through an egress proxy. The worker delivers webhooks. Optional parts are the updater, the email provider and OpenAI, which the API server uses, and backup storage, which the worker uses.';

function SystemMap({ layout, className }: { layout: Layout; className: string }) {
  const id = useId().replace(/[^a-zA-Z0-9]/g, '');
  const { vertical, w, h, gapX, gapY, icon, font } = layout;
  const columns = vertical ? 3 : 5;
  const rows = vertical ? 5 : 3;

  const move = (k: number, size: number, gap: number) => Math.sign(k) * (Math.abs(k) === 2 ? (size + gap) / 2 : (Math.abs(k) * size) / 2);
  const point = ([step, lane, alongSteps, alongLanes]: Stop): [number, number] => {
    const [column, row, dx, dy] = vertical ? [lane, step, alongLanes, alongSteps] : [step, lane, alongSteps, alongLanes];
    return [1 + column * (w + gapX) + w / 2 + move(dx, w, gapX), 1 + row * (h + gapY) + h / 2 + move(dy, h, gapY)];
  };
  const pullBack = ([x, y]: [number, number], [nextX, nextY]: [number, number]): [number, number] => [
    x + Math.sign(nextX - x) * CLEARANCE,
    y + Math.sign(nextY - y) * CLEARANCE,
  ];
  const path = ({ stops, arrow }: Link) => {
    const points = stops.map(point);
    const last = points.length - 1;
    const end = arrow ? pullBack(points[last], points[last - 1]) : points[last];
    const start = arrow === 'both' ? pullBack(points[0], points[1]) : points[0];
    return `M ${[start, ...points.slice(1, last), end].map((p) => p.join(' ')).join(' L ')}`;
  };

  return (
    <svg
      role="img"
      aria-labelledby={`${id}-title ${id}-desc`}
      viewBox={`0 0 ${columns * w + (columns - 1) * gapX + 2} ${rows * h + (rows - 1) * gapY + 2}`}
      className={cn('h-auto w-full', className)}
    >
      <title id={`${id}-title`}>WalnutCMS architecture</title>
      <desc id={`${id}-desc`}>{description}</desc>
      <defs>
        <marker
          id={`${id}-arrow`}
          viewBox="0 0 10 10"
          refX="7.5"
          refY="5"
          markerUnits="userSpaceOnUse"
          markerWidth="9"
          markerHeight="9"
          orient="auto-start-reverse"
        >
          <path d="M 2.5 1.5 L 7.5 5 L 2.5 8.5" fill="none" stroke="var(--viz-edge)" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
        </marker>
      </defs>

      <g fill="none" stroke="var(--viz-edge)" strokeWidth={1.5} strokeLinejoin="round">
        {links.map((link) => {
          const d = path(link);
          return (
            <path
              key={d}
              d={d}
              strokeDasharray={link.optional ? DASH : undefined}
              markerStart={link.arrow === 'both' ? `url(#${id}-arrow)` : undefined}
              markerEnd={link.arrow ? `url(#${id}-arrow)` : undefined}
            />
          );
        })}
      </g>

      {tiles.map(({ lines, icon: Icon, step, lane, hub, optional }) => {
        const [x, y] = point([step, lane, 0, 0]);
        const lineHeight = font * 1.2;
        const top = y - (icon + 8 + lines.length * lineHeight) / 2;
        return (
          <g key={lines.join(' ')}>
            <rect
              x={x - w / 2}
              y={y - h / 2}
              width={w}
              height={h}
              rx={14}
              fill={tint(optional ? 3 : hub ? 16 : 8, '--viz-node')}
              stroke={tint(hub ? 60 : 30, '--viz-node-border')}
              strokeWidth={hub ? 1.5 : 1}
              strokeDasharray={optional ? DASH : undefined}
            />
            <Icon aria-hidden="true" x={x - icon / 2} y={top} width={icon} height={icon} strokeWidth={1.5} className="text-(--viz-accent)" />
            {lines.map((line, i) => (
              <text
                key={line}
                x={x}
                y={top + icon + 8 + lineHeight * (i + 0.78)}
                fontSize={font}
                fontWeight={550}
                textAnchor="middle"
                className="fill-fd-foreground"
              >
                {line}
              </text>
            ))}
          </g>
        );
      })}
    </svg>
  );
}

export function SystemOverviewDiagram() {
  return (
    <Figure
      title="WalnutCMS architecture"
      text={description}
      aside={
        <span className="flex items-center gap-2 text-xs text-(--viz-muted)">
          <svg viewBox="0 0 24 2" className="h-0.5 w-6" aria-hidden="true">
            <line x1="0" y1="1" x2="24" y2="1" stroke="var(--viz-edge)" strokeWidth="1.5" strokeDasharray={DASH} />
          </svg>
          Optional
        </span>
      }
    >
      <SystemMap layout={wide} className="hidden @[620px]:block" />
      <SystemMap layout={narrow} className="mx-auto max-w-105 @[620px]:hidden" />
    </Figure>
  );
}

export function ContentDeliveryDiagram() {
  return (
    <Pipeline
      title="How an entry reaches your website"
      steps={[
        { title: 'Write', sub: 'Every save keeps a version', icon: PenLine },
        { title: 'Review', sub: 'Optional, in the In review stage', icon: Eye },
        { title: 'Publish', sub: 'Right away, or at a time you set', icon: Radio },
        { title: 'Notify', sub: 'A webhook tells your site what changed', icon: Webhook },
        { title: 'Read', sub: 'Your site fetches the entry over REST or GraphQL', icon: Globe, tone: 'neutral' },
      ]}
    />
  );
}
