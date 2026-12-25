import { readFileSync } from 'node:fs';
import { openAPISpecPath } from '@/lib/openapi';
import { BarChart, type BarRow } from './charts';

const families = {
  admin: 'Admin API',
  auth: 'Auth and setup',
  public: 'Public API',
  plugin: 'Plugin and runner APIs',
  apps: 'AI apps',
  other: 'Health',
} as const;

type Family = keyof typeof families;

function familyOf(path: string): Family {
  if (path.startsWith('/api/admin')) return 'admin';
  if (path.startsWith('/api/auth') || path.startsWith('/api/setup') || path === '/api/settings/public') return 'auth';
  if (path.startsWith('/api/plugin') || path.startsWith('/api/runner')) return 'plugin';
  if (path === '/mcp' || path.startsWith('/oauth') || path.startsWith('/.well-known/oauth')) return 'apps';
  if (path.startsWith('/api/v1')) return 'public';
  return 'other';
}

/** Counts operations per tag directly from the contract, so the chart cannot drift. */
function readOperations() {
  const lines = readFileSync(openAPISpecPath, 'utf8').split(/\r?\n/);
  // Keyed by family too: some sections cover routes of more than one API.
  const sections = new Map<string, { tag: string; family: Family; count: number }>();
  let path: string | undefined;
  let total = 0;
  lines.forEach((line, index) => {
    const pathMatch = line.match(/^ {2}(\/[^:]*):\s*$/);
    if (pathMatch) {
      path = pathMatch[1];
      return;
    }
    if (/^\S/.test(line) && !line.startsWith('paths:')) path = undefined;
    if (!path || !/^ {4}(get|post|put|patch|delete):/.test(line)) return;

    let tag = 'Untagged';
    for (let cursor = index + 1; cursor < Math.min(index + 40, lines.length); cursor += 1) {
      if (/^ {4}\S/.test(lines[cursor])) break;
      const inline = lines[cursor].match(/^\s+tags:\s*\[(.+)\]/);
      if (inline) {
        tag = inline[1].trim();
        break;
      }
      if (/^\s+tags:\s*$/.test(lines[cursor])) {
        tag = lines[cursor + 1].trim().replace(/^- /, '');
        break;
      }
    }
    total += 1;
    const family = familyOf(path);
    const key = `${family} ${tag}`;
    const section = sections.get(key) ?? { tag, family, count: 0 };
    section.count += 1;
    sections.set(key, section);
  });
  return { sections: [...sections.values()], total };
}

export function ApiSurfaceChart() {
  const { sections, total } = readOperations();
  const order = Object.keys(families) as Family[];
  const rows: BarRow[] = sections
    .sort(
      (a, b) =>
        order.indexOf(a.family) - order.indexOf(b.family) || b.count - a.count || a.tag.localeCompare(b.tag),
    )
    .map(({ tag, count, family }) => ({ label: tag, value: count, group: families[family] }));

  return (
    <BarChart
      title={`${total} REST operations, by reference section`}
      rows={rows}
      labelWidth={110}
      caption="Counted from openapi.yaml when the docs are built. GraphQL operations are defined separately and count as one HTTP endpoint."
    />
  );
}
