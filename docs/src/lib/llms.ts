import { llms } from 'fumadocs-core/source';
import { absoluteUrl, toPlainMarkdown } from './markdown';
import { appDescription, appName, docsRoute } from './shared';
import { getSections, getSectionUrl, type Page, source } from './source';

const referenceUrl = `${docsRoute}/reference`;

// Fumadocs writes the Markdown copy of each page and the files of each section.
// The two files at the root and the full reference are written below.
const generated = llms(source, {
  renderPage: (page) => renderPage(page),
  // Links to pages end in ".md" and links to files in ".txt".
  renderUrl: (item) => absoluteUrl(/\.(?:md|txt)$/.test(item.url) ? item.url : `${item.url}.md`),
  renderDescription: (node) =>
    oneLine(
      node.type === 'page'
        ? source.getNodePage(node)?.data.description
        : typeof node.description === 'string' ? node.description : '',
    ),
  // The reference has a page for every endpoint, so it gets an index of its own.
  section: (folder) => Boolean(folder.root) && { collapse: getSectionUrl(folder) === referenceUrl },
});

export const getLLMFiles = generated.files;

export async function renderLLMFile(path: string) {
  if (path === '/llms.txt') return renderIndex();
  if (path === '/llms-full.txt') return renderFull();
  if (path === `${referenceUrl}/llms-full.txt`) return renderReference();
  return (await generated.serve(path))?.text();
}

const intro = `# ${appName}

> ${appDescription}`;

/** https://llmstxt.org */
function renderIndex() {
  const sections = getSections().map((section) => {
    const isReference = section.url === referenceUrl;
    const links = isReference
      ? [
          link('Endpoint index', `${referenceUrl}/llms.txt`, 'Every REST endpoint, grouped by area'),
          link('All endpoints in one file', `${referenceUrl}/llms-full.txt`, 'Every endpoint with its schemas'),
          link('OpenAPI contract', '/openapi.yaml', 'The complete machine-readable contract'),
        ]
      : section.pages.map((page) => link(page.data.title, `${page.url}.md`, page.data.description));
    return `## ${section.name}\n\n${links.join('\n')}`;
  });

  return `${intro}

Every page has a Markdown copy at its address plus \`.md\`. [All guides in one file](${absoluteUrl('/llms-full.txt')}) are also available, and so is one file per section, such as [Guides](${absoluteUrl(`${docsRoute}/guides/llms-full.txt`)}).

${sections.join('\n\n')}
`;
}

/** Leaves out the endpoint pages, which are nearly half the text and mostly JSON. */
async function renderFull() {
  const pages = getSections()
    .flatMap((section) => section.pages)
    .filter((page) => page.type === 'docs');

  return `${intro}

This file has every guide. For REST endpoints, see the [endpoint index](${absoluteUrl(`${referenceUrl}/llms.txt`)}) or the [OpenAPI contract](${absoluteUrl('/openapi.yaml')}).

${(await Promise.all(pages.map((page) => renderPage(page)))).join('\n\n')}
`;
}

/** Endpoints share most of their schemas, so this file has each schema once, at the end. */
async function renderReference() {
  const { pages } = getSections().find((section) => section.url === referenceUrl)!;
  const endpoint = pages.find((page) => page.type === 'openapi')!;
  const { components } = endpoint.data.getSchema().bundled;

  return `${(await Promise.all(pages.map((page) => renderPage(page, false)))).join('\n\n')}

# Shared components

The schemas, parameters, and responses that the endpoints refer to.

${jsonBlock({ components })}
`;
}

/** An endpoint comes with the components it uses, so its page can be read alone. */
async function renderPage(page: Page, withComponents = true) {
  const heading = `# ${page.data.title}

${[page.data.description, `Source: ${absoluteUrl(page.url)}`].filter(Boolean).join('\n\n')}`;

  if (page.type === 'docs') return `${heading}\n\n${toPlainMarkdown(await page.data.getText('processed'))}`;

  const { operations = [] } = page.data.getOpenAPIPageProps();
  const { bundled } = page.data.getSchema();
  const paths = Object.fromEntries(
    operations.map(({ path, method }) => [path, { [method]: bundled.paths?.[path]?.[method] }]),
  );

  const components = withComponents ? getUsedComponents(bundled, paths) : undefined;

  return `${heading}

${jsonBlock({ openapi: bundled.openapi, servers: bundled.servers, paths, components })}`;
}

type Schema = ReturnType<Extract<Page, { type: 'openapi' }>['data']['getSchema']>['bundled'];

/** The components that `paths` refers to, and the ones those refer to in turn. */
function getUsedComponents(schema: Schema, paths: object) {
  const all = (schema.components ?? {}) as Record<string, Record<string, unknown>>;
  const used: typeof all = {};

  function collect(value: unknown) {
    if (!value || typeof value !== 'object') return;
    for (const [key, child] of Object.entries(value)) {
      const [, kind, name] = (key === '$ref' && String(child).match(/^#\/components\/([^/]+)\/([^/]+)/)) || [];
      if (kind && name) include(kind, name);
      else collect(child);
    }
  }

  function include(kind: string, name: string) {
    if (used[kind]?.[name] || !all[kind]?.[name]) return;
    (used[kind] ??= {})[name] = all[kind][name];
    collect(all[kind][name]);
  }

  collect(paths);
  // Operations refer to security schemes by name.
  for (const operation of Object.values(paths).flatMap((methods) => Object.values(methods as object))) {
    const security: object[] = operation?.security ?? schema.security ?? [];
    for (const name of security.flatMap(Object.keys)) include('securitySchemes', name);
  }
  return used;
}

function jsonBlock(value: object) {
  return `\`\`\`json\n${JSON.stringify(value, null, 2)}\n\`\`\``;
}

function link(name: string | undefined, path: string, notes?: string) {
  const text = `- [${name}](${absoluteUrl(path)})`;
  return notes ? `${text}: ${oneLine(notes)}` : text;
}

function oneLine(text = '') {
  return text.replace(/\s+/g, ' ').trim();
}
