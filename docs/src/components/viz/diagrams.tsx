// Named diagrams used from MDX. Each one states facts from the code, so update it
// together with the behavior it shows.
import {
  Activity,
  AppWindow,
  Archive,
  ArchiveRestore,
  BadgeCheck,
  Ban,
  BellRing,
  Bot,
  Bug,
  Camera,
  ChartColumn,
  Check,
  CircleCheck,
  CirclePlay,
  ClipboardCheck,
  Clock,
  Code,
  Cog,
  Container,
  Copy,
  Crown,
  Database,
  Download,
  Eye,
  FileCheck,
  FileInput,
  FileText,
  Files,
  Fingerprint,
  Flag,
  Gauge,
  GitBranch,
  Globe,
  HardDrive,
  Hash,
  Image,
  Inbox,
  KeyRound,
  Languages,
  Layers,
  ListChecks,
  Lock,
  LogIn,
  type LucideIcon,
  Network,
  Package,
  PenLine,
  Pencil,
  Puzzle,
  Radio,
  RefreshCw,
  Save,
  ScanEye,
  ScrollText,
  Send,
  Server,
  Settings,
  ShieldCheck,
  Shrink,
  Sparkles,
  Tags,
  Terminal,
  Timer,
  Undo2,
  Upload,
  UserCheck,
  Users,
  Waypoints,
  Webhook,
  Wrench,
  Zap,
} from 'lucide-react';
import { BarChart } from './charts';
import { Figure, Flow, type FlowNode, IconTile, Pipeline } from './flow';

export { ContentDeliveryDiagram, SystemOverviewDiagram } from './architecture';

export function RequestPipelineDiagram() {
  return (
    <Pipeline
      title="Middleware every request passes through, in order"
      columns={4}
      steps={[
        { title: 'Request ID', sub: 'Tags each request for log tracing', icon: Hash },
        { title: 'Client IP', sub: 'Trusts proxy headers only from configured proxies', icon: Network },
        { title: 'Error recovery', sub: 'Catches crashes and returns a safe 500 error', icon: Bug },
        { title: 'Compression', sub: 'Compresses responses and normalizes slashes', icon: Shrink },
        { title: 'Logger', sub: 'Records method, path, status, and duration', icon: ScrollText },
        { title: 'Security headers', sub: 'Browser protections', icon: ShieldCheck },
        { title: 'CORS', sub: 'Allowed browser origins', icon: Globe },
        { title: 'Maintenance guard', sub: 'Pauses traffic during a restore or update', icon: Wrench },
      ]}
    />
  );
}

export function DevelopmentFlowDiagram() {
  return (
    <Flow
      title="Development: two processes"
      description="The browser loads the dashboard from the Vite dev server on port 5173. Vite proxies /api, /mcp, and the OAuth routes to the Go server on port 8080, which uses PostgreSQL."
      height={56}
      nodes={[
        { id: 'browser', x: 0, y: 0, w: 156, h: 56, title: 'Browser', sub: 'localhost:5173', mono: true, icon: AppWindow, tone: 'neutral' },
        { id: 'vite', x: 188, y: 0, w: 160, h: 56, title: 'Vite dev server', sub: 'Hot reload', icon: Zap, tone: 'accent' },
        { id: 'go', x: 458, y: 0, w: 152, h: 56, title: 'Go server', sub: 'localhost:8080', mono: true, icon: Server, tone: 'accent' },
        { id: 'db', x: 642, y: 0, w: 138, h: 56, title: 'PostgreSQL', icon: Database, tone: 'neutral' },
      ]}
      edges={[
        { from: 'browser', to: 'vite' },
        { from: 'vite', to: 'go', label: '/api, /mcp, /oauth' },
        { from: 'go', to: 'db' },
      ]}
    />
  );
}

export function ProductionFlowDiagram() {
  return (
    <Flow
      title="Production: one program behind a reverse proxy"
      description="The browser connects over HTTPS to a reverse proxy or ingress, which forwards to WalnutCMS. WalnutCMS serves the API and the embedded dashboard, does the background work, and uses PostgreSQL and media storage. A plugin runner, a separate service from the same binary, connects to WalnutCMS over HTTP."
      height={180}
      nodes={[
        { id: 'browser', x: 0, y: 32, w: 140, h: 56, title: 'Browser', sub: 'Or your app', icon: AppWindow, tone: 'neutral' },
        { id: 'proxy', x: 196, y: 32, w: 160, h: 56, title: 'Reverse proxy', sub: 'Such as Caddy', icon: Waypoints, tone: 'neutral' },
        { id: 'cms', x: 392, y: 26, w: 184, h: 68, title: 'WalnutCMS', sub: 'API, dashboard, worker', icon: Server, tone: 'accent' },
        { id: 'runner', x: 392, y: 126, w: 184, h: 54, title: 'Plugin runner', sub: 'A separate service', icon: Container, tone: 'accent' },
        { id: 'db', x: 612, y: 0, w: 168, h: 54, title: 'PostgreSQL', sub: 'All CMS data', icon: Database, tone: 'neutral' },
        { id: 'media', x: 612, y: 66, w: 168, h: 54, title: 'Media storage', sub: 'R2, S3, or local', icon: HardDrive, tone: 'neutral' },
      ]}
      edges={[
        { from: 'browser', to: 'proxy', label: 'HTTPS' },
        { from: 'proxy', to: 'cms' },
        { points: [[576, 60], [594, 60], [594, 27], [612, 27]] },
        { points: [[576, 60], [594, 60], [594, 93], [612, 93]] },
        { from: 'runner', to: 'cms' },
      ]}
    />
  );
}

export function ScalingDiagram() {
  return (
    <Flow
      title="A scaled deployment"
      description="A reverse proxy or ingress sends traffic to any number of API replicas. Worker replicas run separately: every worker delivers webhooks, and one of them at a time runs scheduled publishing, backups, and cleanup. API and worker replicas share PostgreSQL and media storage. Plugin runners connect only to the API and hold no database access, and an egress proxy is their only way to the internet."
      height={318}
      regions={[{ x: 560, y: 0, w: 220, h: 206, label: 'Shared by API and workers' }]}
      nodes={[
        { id: 'edge', x: 0, y: 17, w: 180, h: 60, title: 'Edge or ingress', sub: 'HTTPS, rate limits', icon: Waypoints, tone: 'neutral' },
        {
          id: 'api', x: 240, y: 0, w: 260, h: 94, title: 'API replicas', icon: Server, tone: 'accent',
          rows: ['HTTP API and dashboard', 'Built-in email and OpenAI plugins'],
        },
        {
          id: 'worker', x: 240, y: 112, w: 260, h: 94, title: 'Worker replicas', icon: Cog, tone: 'accent',
          rows: ['Webhooks on every worker', 'Schedules, backups, cleanup on one'],
        },
        {
          id: 'runner', x: 240, y: 224, w: 260, h: 94, title: 'Plugin runners', icon: Container, tone: 'accent',
          rows: ['Sandboxed sidecar plugins', 'No database access, no CMS secrets'],
        },
        { id: 'egress', x: 560, y: 241, w: 220, h: 60, title: 'Egress proxy', sub: 'Public internet, if approved', icon: Globe, tone: 'accent' },
        {
          id: 'db', x: 572, y: 34, w: 196, h: 98, title: 'PostgreSQL', icon: Database, tone: 'neutral',
          rows: ['CMS data, webhook outbox,', 'locks, worker election'],
        },
        { id: 'media', x: 572, y: 142, w: 196, h: 52, title: 'Media storage', sub: 'Per site', icon: HardDrive, tone: 'neutral' },
      ]}
      edges={[
        { from: 'edge', to: 'api' },
        { points: [[500, 47], [560, 47]] },
        { points: [[500, 159], [560, 159]] },
        { points: [[240, 271], [210, 271], [210, 66], [240, 66]] },
        { from: 'runner', to: 'egress' },
      ]}
    />
  );
}

export function WorkflowDiagram() {
  return (
    <Flow
      title="The default workflow, editorial_default"
      description="Entries start in Draft. Draft can move to In review, Scheduled, or Published. In review can move back to Draft, or on to Scheduled or Published. Scheduled can return to Draft through Unschedule and edit, and a worker publishes it when due. Published returns to Draft through Start revision, while the published version stays live."
      height={326}
      caption="Authors can submit for review and start a revision. Every other transition requires editor, admin, or super admin by default. Scheduling, publishing, and unscheduling also need content:publish."
      nodes={[
        { id: 'draft', x: 0, y: 122, w: 150, h: 60, title: 'Draft', sub: 'draft', mono: true, icon: Pencil, tone: 'draft' },
        { id: 'review', x: 315, y: 122, w: 150, h: 60, title: 'In review', sub: 'in_review', mono: true, icon: Eye, tone: 'review' },
        { id: 'published', x: 630, y: 122, w: 150, h: 60, title: 'Published', sub: 'published', mono: true, icon: Radio, tone: 'published' },
        { id: 'scheduled', x: 315, y: 262, w: 150, h: 60, title: 'Scheduled', sub: 'scheduled', mono: true, icon: Clock, tone: 'scheduled' },
      ]}
      edges={[
        { points: [[746, 122], [746, 22], [34, 22], [34, 122]], label: 'Start revision' },
        { points: [[104, 122], [104, 72], [676, 72], [676, 122]], label: 'Publish' },
        { points: [[150, 140], [315, 140]], label: 'Submit for review' },
        { points: [[315, 164], [150, 164]], label: 'Request changes', labelBelow: true },
        { points: [[465, 152], [630, 152]], label: 'Publish' },
        { points: [[390, 182], [390, 262]], label: 'Schedule' },
        { points: [[104, 182], [104, 280], [315, 280]], label: 'Schedule' },
        { points: [[315, 304], [34, 304], [34, 182]], label: 'Unschedule and edit', labelAt: [210, 304], labelBelow: true },
        { points: [[465, 292], [705, 292], [705, 182]], label: 'Published by the worker when due' },
      ]}
    />
  );
}

export function RevisionTimelineDiagram() {
  return (
    <Flow
      title="A revision keeps the published version live"
      description="An editor publishes version 1, which goes live. Start revision creates version 2 as a new draft and an edit creates version 3, while the public API keeps serving version 1. Publishing version 3 replaces version 1 on the public API."
      height={228}
      regions={[
        { x: 0, y: 0, w: 780, h: 100, label: 'Editors' },
        { x: 0, y: 128, w: 780, h: 100, label: 'Public API' },
      ]}
      nodes={[
        { id: 'v1', x: 14, y: 34, w: 140, h: 52, title: 'Version 1', sub: 'Draft', icon: Pencil, tone: 'draft' },
        { id: 'v2', x: 292, y: 34, w: 140, h: 52, title: 'Version 2', sub: 'New draft', icon: Pencil, tone: 'draft' },
        { id: 'v3', x: 506, y: 34, w: 140, h: 52, title: 'Version 3', sub: 'Edited draft', icon: Pencil, tone: 'draft' },
        { id: 'live1', x: 84, y: 162, w: 492, h: 52, title: 'Version 1 is live', sub: 'Unchanged while the revision is edited', icon: Radio, tone: 'published', tinted: true },
        { id: 'live3', x: 588, y: 162, w: 178, h: 52, title: 'Version 3 is live', sub: 'Replaces version 1', icon: Radio, tone: 'published', tinted: true },
      ]}
      edges={[
        { points: [[108, 86], [108, 162]], label: 'Publish' },
        { from: 'v1', to: 'v2', label: 'Start revision' },
        { from: 'v2', to: 'v3', label: 'Save' },
        { points: [[618, 86], [618, 162]], label: 'Publish' },
      ]}
    />
  );
}

export function AccessDecisionDiagram() {
  return (
    <Flow
      title="How a site request is authorized"
      description="If the user is a super admin, the request is allowed. Otherwise the user needs a role on that site, or the request is denied with 403. The site role must then grant the required permission, or the request is denied with 403. If it does, the request is allowed."
      height={236}
      nodes={[
        { id: 'deny', x: 382, y: 0, w: 398, h: 50, title: 'Denied', sub: '403 Forbidden', icon: Ban, tone: 'danger', tinted: true },
        { id: 'request', x: 0, y: 90, w: 142, h: 56, title: 'Site request', sub: 'Signed in', icon: LogIn, tone: 'neutral' },
        { id: 'super', x: 184, y: 90, w: 152, h: 56, title: 'Super admin?', sub: 'Global role', icon: Crown, tone: 'accent' },
        { id: 'member', x: 382, y: 90, w: 158, h: 56, title: 'Has a site role?', sub: 'Site membership', icon: UserCheck, tone: 'accent' },
        { id: 'perm', x: 586, y: 90, w: 194, h: 56, title: 'Has the permission?', sub: 'Granted by the site role', icon: KeyRound, tone: 'accent' },
        { id: 'allow', x: 184, y: 186, w: 596, h: 50, title: 'Allowed', icon: Check, tone: 'published', tinted: true },
      ]}
      edges={[
        { from: 'request', to: 'super' },
        { from: 'super', to: 'member', label: 'No' },
        { from: 'member', to: 'perm', label: 'Yes' },
        { points: [[461, 90], [461, 50]], label: 'No' },
        { points: [[683, 90], [683, 50]], label: 'No' },
        { points: [[260, 146], [260, 186]], label: 'Yes' },
        { points: [[683, 146], [683, 186]], label: 'Yes' },
      ]}
    />
  );
}

type Item = { label: string; icon: LucideIcon };

const sharedItems: Item[] = [
  { label: 'Users', icon: Users },
  { label: 'Roles', icon: ShieldCheck },
  { label: 'Settings', icon: Settings },
  { label: 'Plugins', icon: Puzzle },
  { label: 'Backups', icon: Archive },
  { label: 'Updates', icon: RefreshCw },
];

const siteItems: Item[] = [
  { label: 'Content types', icon: ListChecks },
  { label: 'Entries', icon: FileText },
  { label: 'Workflows', icon: GitBranch },
  { label: 'Taxonomies', icon: Tags },
  { label: 'Media storage', icon: Image },
  { label: 'Forms', icon: FileInput },
  { label: 'Webhooks', icon: Webhook },
  { label: 'API keys', icon: KeyRound },
  { label: 'Languages', icon: Languages },
  { label: 'Cache policies', icon: Gauge },
  { label: 'AI app access', icon: Bot },
  { label: 'Analytics', icon: ChartColumn },
];

function ItemBox({ name, detail, icon, accent, items, grid }: { name: string; detail: string; icon: LucideIcon; accent?: boolean; items: Item[]; grid: string }) {
  return (
    <section className="rounded-[10px] border border-(--viz-node-border) bg-(--viz-node) p-3.5">
      <div className="flex items-center gap-2.5">
        <IconTile icon={icon} tone={accent ? 'accent' : 'neutral'} small />
        <div className="min-w-0">
          <div className="text-[13px] leading-tight font-medium text-fd-foreground">{name}</div>
          <div className="mt-0.5 text-xs leading-tight text-(--viz-muted)">{detail}</div>
        </div>
      </div>
      <ul className={`m-0 mt-3.5 grid list-none gap-x-3 gap-y-2.5 p-0 text-xs text-(--viz-muted) ${grid}`}>
        {items.map(({ label, icon: Icon }) => (
          <li key={label} className="m-0 flex min-w-0 items-center gap-2 p-0">
            <Icon aria-hidden="true" className="size-3.5 shrink-0 opacity-75" />
            {label}
          </li>
        ))}
      </ul>
    </section>
  );
}

const listItems = (items: Item[]) => items.map(({ label }) => label).join(', ');

export function MultiSiteDiagram() {
  const siteGrid = 'grid-cols-2 @lg:grid-cols-3 @2xl:grid-cols-2 @3xl:grid-cols-3';
  return (
    <Figure
      title="What one instance shares, and what each site owns"
      text={`- Shared by every site: ${listItems(sharedItems)}\n- Separate for each site: ${listItems(siteItems)}`}
    >
      <div className="grid gap-3 @2xl:grid-cols-2">
        <div className="@2xl:col-span-2">
          <ItemBox name="Your instance" detail="Shared by every site" icon={Server} accent items={sharedItems} grid="grid-cols-2 @lg:grid-cols-3 @2xl:grid-cols-6" />
        </div>
        <ItemBox name="Marketing" detail="One site, with its own" icon={Globe} items={siteItems} grid={siteGrid} />
        <ItemBox name="Docs" detail="Another site, with its own" icon={Globe} items={siteItems} grid={siteGrid} />
      </div>
    </Figure>
  );
}

export function SchemaPipelineDiagram() {
  return (
    <Pipeline
      title="From a model change to a migrated database"
      steps={[
        { title: 'Edit GORM models', sub: 'Constraints live in internal/models', icon: PenLine },
        { title: 'Load the schema', sub: 'cmd/schema-loader selects current models', icon: Database },
        { title: 'Generate SQL', sub: 'make schema-diff runs Atlas', icon: Terminal },
        { title: 'Review safety', sub: 'make schema-review flags breaking statements', icon: ScanEye },
        { title: 'Apply', sub: 'make migrate runs golang-migrate', icon: CircleCheck },
      ]}
    />
  );
}

export function DataModelDiagram() {
  const box = (id: string, x: number, y: number, title: string, icon: LucideIcon, rows: string[], w = 242, h = 102): FlowNode => ({
    id, x, y, w, h, title, icon, rows, mono: true, tone: 'neutral',
  });
  return (
    <Flow
      title="The main tables and how they relate"
      description="The sites table is the root. Users join sites through user_sites, and AI app grants join sites through agent_grant_sites. Every content, workflow, taxonomy, media, form, and webhook table belongs to one site: content_types, content_entries with content_versions, workflow_definitions with workflow_stages and workflow_transitions, taxonomy_definitions with taxonomy_terms, assets with asset_variants, asset_folders, forms with form_responses, webhook_endpoints with webhook_deliveries, and webhook_outbox_events."
      height={424}
      caption="A simplified view. An indented table belongs to the one above it, and a table named on an arrow joins its two ends. Plugins, backups, audit logs, and the migration ledger are described below."
      regions={[{ x: 0, y: 160, w: 780, h: 264, label: 'Belongs to one site' }]}
      nodes={[
        box('people', 0, 0, 'People', Users, ['users', '> user_sessions', 'roles', '> role_permissions'], 190, 122),
        { ...box('sites', 304, 0, 'Sites', Globe, ['sites', '> site_locales', '> site_api_keys'], 172, 122), tone: 'accent' },
        box('agents', 600, 0, 'AI apps', Bot, ['agent_grants', '> agent_tokens'], 180, 122),
        box('content', 14, 194, 'Content', FileText, ['content_types', 'content_entries', '> content_versions']),
        box('workflows', 269, 194, 'Workflows', GitBranch, ['workflow_definitions', '> workflow_stages', '> workflow_transitions']),
        box('taxonomies', 524, 194, 'Taxonomies', Tags, ['taxonomy_definitions', '> taxonomy_terms']),
        box('media', 14, 308, 'Media', Image, ['assets', '> asset_variants', 'asset_folders']),
        box('forms', 269, 308, 'Forms', FileInput, ['forms', '> form_responses']),
        box('webhooks', 524, 308, 'Webhooks', Webhook, ['webhook_endpoints', '> webhook_deliveries', 'webhook_outbox_events']),
      ]}
      edges={[
        { from: 'people', to: 'sites', label: 'user_sites' },
        { from: 'agents', to: 'sites', label: 'agent_grant_sites' },
        { points: [[390, 122], [390, 160]] },
      ]}
    />
  );
}

export function PublicRequestDiagram() {
  return (
    <Pipeline
      title="What a public read goes through"
      steps={[
        { title: 'Active site', sub: 'Otherwise 404, same as an unknown site', icon: Globe },
        { title: 'Protocol enabled', sub: 'API mode allows REST or GraphQL, otherwise 404', icon: Code },
        { title: 'Access policy', sub: 'A valid key when required, otherwise 401', icon: KeyRound },
        { title: 'Response cache', sub: 'Applies the matching cache policy', icon: Gauge },
        { title: 'Published content', sub: 'Public content types only', icon: FileCheck },
      ]}
    />
  );
}

export function DeviceAuthDiagram() {
  return (
    <Pipeline
      title="Device-bound sessions"
      legend={[
        { tone: 'neutral', label: 'Browser or client' },
        { tone: 'accent', label: 'WalnutCMS' },
      ]}
      steps={[
        { title: 'Create a key', sub: 'Browser creates a private key that stays on the device', icon: Fingerprint, tone: 'neutral' },
        { title: 'Sign in', sub: 'Password plus the device public key', icon: LogIn, tone: 'neutral' },
        { title: 'Open a session', sub: 'Server saves the key and starts the session', icon: KeyRound },
        { title: 'Sign each request', sub: 'Attaches a short-lived proof header', icon: PenLine, tone: 'neutral' },
        { title: 'Verify', sub: 'Checks key, route, time, and one-time use', icon: BadgeCheck },
      ]}
    />
  );
}

export function WebhookPipelineDiagram() {
  return (
    <Pipeline
      title="How an event reaches your endpoint"
      steps={[
        { title: 'Change is saved', sub: 'Saved alongside the event so nothing is missed', icon: Save },
        { title: 'Queued', sub: 'Creates one delivery copy per endpoint', icon: Copy },
        { title: 'Worker picks it up', sub: 'Locks the item so only one worker sends it', icon: Cog },
        { title: 'Signed POST', sub: 'Sent in the background so saving stays fast', icon: Send },
        { title: 'Result recorded', sub: 'Success, scheduled retry, or final failure', icon: ClipboardCheck },
      ]}
    />
  );
}

export function WebhookRetryChart() {
  return (
    <BarChart
      title="Minimum wait before each retry"
      labelWidth={80}
      caption="Attempt 1 runs immediately. Each wait grows by up to 20% of random jitter, and a valid Retry-After on 429 or 503 can extend it to at most two hours."
      rows={[
        { label: 'Attempt 2', value: 1, display: '1 minute' },
        { label: 'Attempt 3', value: 5, display: '5 minutes' },
        { label: 'Attempt 4', value: 30, display: '30 minutes' },
        { label: 'Attempt 5', value: 120, display: '2 hours' },
      ]}
    />
  );
}

export function RetentionChart() {
  return (
    <BarChart
      title="How long data is kept by default"
      labelWidth={130}
      caption="Webhook deliveries are kept for 7, 30, or 90 days, chosen per endpoint. Form responses that are not spam are never deleted automatically. Backups have their own retention."
      rows={[
        { label: 'Spam responses', value: 7, display: '7 days' },
        { label: 'Sent email log', value: 7, display: '7 days' },
        { label: 'Webhook deliveries', value: 30, display: '30 days' },
        { label: 'API usage history', value: 90, display: '90 days' },
        { label: 'Audit log', value: 365, display: '365 days' },
      ]}
    />
  );
}

export function BackupRestoreDiagram() {
  return (
    <Pipeline
      title="What happens during a restore"
      steps={[
        { title: 'Download', sub: 'Database and media, while the CMS keeps running', icon: Download },
        { title: 'Maintenance', sub: 'The API returns 503 and running work finishes', icon: Wrench },
        { title: 'Safety backup', sub: 'A protected backup of the current state', icon: ShieldCheck },
        { title: 'Restore database', sub: 'pg_restore in one transaction, then migrations', icon: ArchiveRestore },
        { title: 'Reload and reopen', sub: 'Settings and plugins reload first', icon: RefreshCw },
      ]}
    />
  );
}

export function UpdateCheckpointsDiagram() {
  return (
    <Pipeline
      title="The checkpoints of an update or rollback"
      caption="A failure keeps the last checkpoint. Resume preserved operation continues from it, and a rollback skips the migration steps."
      steps={[
        { title: 'planned', sub: 'Approved plan, valid for ten minutes', icon: ClipboardCheck, phase: 'Prepare' },
        { title: 'staged', sub: 'Release downloaded and verified', icon: Package },
        { title: 'fenced', sub: 'Writes stopped and drained', icon: Lock, phase: 'Protect' },
        { title: 'protected', sub: 'Encrypted recovery point, verified', icon: ShieldCheck },
        { title: 'migrating', sub: 'Forward migrations and data changes', icon: Database, phase: 'Change the database' },
        { title: 'migrated', sub: 'Migration records and checksums saved', icon: ListChecks },
        { title: 'activating', sub: 'The selected release starts', icon: CirclePlay, phase: 'Activate' },
        { title: 'verifying', sub: 'Private health and compatibility checks', icon: Activity },
        { title: 'verified', sub: 'Safe to reopen traffic', icon: BadgeCheck },
        { title: 'complete', sub: 'Traffic restored', icon: Flag, phase: 'Done' },
      ]}
    />
  );
}

export function RollbackExampleDiagram() {
  const columns = [14, 214, 414, 614];
  const release = { y: 34, w: 152, h: 52, icon: Package, tone: 'accent' } as const;
  const database = { y: 148, w: 152, h: 52, icon: Database, tone: 'neutral' } as const;
  return (
    <Flow
      title="Rollback changes the application, never the database"
      description="The application moves from 2.0 to 2.1, back to 2.0, and on to 2.2. The database only moves forward: upgrading to 2.1 applies migration M21, rolling back keeps it, and upgrading to 2.2 applies only M22."
      height={214}
      regions={[
        { x: 0, y: 0, w: 780, h: 100, label: 'Application release' },
        { x: 0, y: 114, w: 780, h: 100, label: 'Database, forward only' },
      ]}
      nodes={[
        { ...release, id: 'a0', x: columns[0], title: '2.0', sub: 'Installed' },
        { ...release, id: 'a1', x: columns[1], title: '2.1', sub: 'Upgraded' },
        { ...release, id: 'a2', x: columns[2], title: '2.0', sub: 'Rolled back', icon: Undo2, tone: 'review' },
        { ...release, id: 'a3', x: columns[3], title: '2.2', sub: 'Upgraded' },
        { ...database, id: 'd0', x: columns[0], title: 'Up to 2.0', sub: 'Starting point' },
        { ...database, id: 'd1', x: columns[1], title: 'Adds M21', sub: 'During upgrade' },
        { ...database, id: 'd2', x: columns[2], title: 'Keeps M21', sub: 'Nothing undone' },
        { ...database, id: 'd3', x: columns[3], title: 'Adds M22', sub: 'M21 not repeated' },
      ]}
      edges={[
        { from: 'a0', to: 'a1' },
        { from: 'a1', to: 'a2' },
        { from: 'a2', to: 'a3' },
        { from: 'd0', to: 'd1' },
        { from: 'd1', to: 'd2' },
        { from: 'd2', to: 'd3' },
      ]}
    />
  );
}

export function AnalyticsPipelineDiagram() {
  return (
    <Pipeline
      title="How API usage reaches the Analytics page"
      caption="Requests never write to the database, and the table grows with distinct combinations per hour rather than with traffic. Rows older than 90 days are deleted by default."
      steps={[
        { title: 'Public request', sub: 'REST read or GraphQL, on an active site', icon: Globe },
        { title: 'Count in memory', sub: 'Batched per server process, up to 10,000 rows', icon: Zap },
        { title: 'Save every minute', sub: 'Written to hourly usage totals and on shutdown', icon: Timer },
        { title: 'Summarize', sub: 'Fast queries, cached for one minute', icon: Layers },
        { title: 'Analytics page', sub: 'Per site, over 7, 30, or 90 days', icon: ChartColumn },
      ]}
    />
  );
}

export function AssetUploadDiagram() {
  return (
    <Pipeline
      title="What happens when a file is uploaded"
      caption="Uploads without a browser thumbnail, such as API clients and plugin imports, queue a job that makes one on the server. A thumbnail never fails the original upload."
      legend={[
        { tone: 'neutral', label: 'Your browser' },
        { tone: 'accent', label: 'WalnutCMS' },
      ]}
      steps={[
        { title: 'Make a thumbnail', sub: 'For images, up to 480 px', icon: Image, tone: 'neutral' },
        { title: 'Send the file', sub: 'With its thumbnail, in one request', icon: Upload, tone: 'neutral' },
        { title: 'Validate', sub: 'File structure and image headers', icon: ScanEye },
        { title: 'Store the original', sub: 'In R2, S3, or the local media folder', icon: HardDrive },
        { title: 'Save the record', sub: 'Asset details in PostgreSQL', icon: Database },
      ]}
    />
  );
}

export function FormSubmissionDiagram() {
  return (
    <Pipeline
      title="How a public submission is handled"
      steps={[
        { title: 'Rate limit', sub: '20 submissions per minute per visitor IP', icon: Gauge },
        { title: 'Form is active', sub: 'Inactive forms are rejected', icon: FileInput },
        { title: 'Spam check', sub: 'A filled hidden trap field marks spam', icon: Bug },
        { title: 'Validation', sub: 'Missing or invalid fields return an error', icon: ListChecks },
        { title: 'Saved', sub: 'Stored in the dashboard and returns a receipt ID', icon: Inbox },
      ]}
    />
  );
}

export function WordPressImportDiagram() {
  return (
    <Pipeline
      title="How a WordPress import runs"
      caption="The CMS records every imported item, so a new import after an interruption skips what is already there."
      steps={[
        { title: 'Upload the export', sub: 'The .xml file from WordPress', icon: Upload },
        { title: 'Runner starts it', sub: 'wp-migrator runs in a sandbox on the plugin runner', icon: Container },
        { title: 'Import terms', sub: 'Categories, then tags', icon: Tags },
        { title: 'Copy media', sub: 'From your live site to the site’s media storage', icon: Image },
        { title: 'Import posts', sub: 'Converted to rich text, in batches', icon: Files },
      ]}
    />
  );
}

export function AIReviewDiagram() {
  return (
    <Pipeline
      title="AI suggestions are always reviewed first"
      columns={4}
      steps={[
        { title: 'Generate', sub: 'Runs the selected action', icon: Sparkles },
        { title: 'Review', sub: 'The suggestion opens in a dialog', icon: Eye },
        { title: 'Apply', sub: 'Updates the editor only, nothing is saved', icon: PenLine },
        { title: 'Save draft', sub: 'Creates a content version', icon: Save },
      ]}
    />
  );
}

export function MonitoringFlowDiagram() {
  return (
    <Pipeline
      title="How metrics are collected"
      columns={4}
      steps={[
        { title: 'Events and probes', sub: 'Counters in memory, database probes every 30 seconds', icon: Activity },
        { title: 'Cached snapshot', sub: 'Scrapes never query PostgreSQL', icon: Camera },
        { title: 'Private /metrics', sub: 'A separate listener, no authentication', icon: Lock },
        { title: 'Prometheus rules', sub: 'Evaluate alerts from the supplied rule file', icon: BellRing },
      ]}
    />
  );
}
