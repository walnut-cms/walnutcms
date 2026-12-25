import { questions } from './faq';
import { description, docs, docsOrigin, name } from './site';
import { slides } from './tour';

const link = (label: string, href: string, notes: string) => `- [${label}](${href}): ${notes}`;

// Each docs page has a Markdown copy at its address plus ".md".
const page = (path: string) => `${docs(path)}.md`;

/** The website in Markdown, for /llms.txt and /index.md. */
export const text = `# ${name}

> ${description}

This is the product website. The documentation at ${docsOrigin} has the details.

## Features

${slides.map(({ title, guide, description }) => link(title, page(guide), description)).join('\n')}

## Common questions

${questions.map(({ question, answer }) => `### ${question}\n\n${answer}`).join('\n\n')}

## Documentation

${[
  link('Documentation index', `${docsOrigin}/llms.txt`, 'Every documentation page, with a short description'),
  link('Full documentation', `${docsOrigin}/llms-full.txt`, 'All guides in one Markdown file'),
  link('Full API reference', `${docsOrigin}/docs/reference/llms-full.txt`, 'Every REST endpoint with its schemas'),
  link('Introduction', page('guides'), 'What WalnutCMS is and what it does'),
  link('Quick start', page('guides/quick-start'), 'Run it locally and publish a first article'),
  link('AI apps', page('guides/ai-apps'), 'Connect Claude, ChatGPT, or another MCP app to a site'),
  link('Self-hosting', page('self-hosting'), 'Requirements and install methods'),
  link('Updates and rollback', page('self-hosting/updates'), 'Switch releases without losing edits'),
  link('Backups', page('self-hosting/backups'), 'Schedule backups and restore a snapshot'),
  link('Plugins', page('plugins'), 'Sandboxed plugins and their permissions'),
  link('Public content API', page('api/public-content'), 'Read published content over REST'),
  link('GraphQL API', page('api/graphql'), 'Read published content over GraphQL'),
  link('OpenAPI contract', `${docsOrigin}/openapi.yaml`, 'The machine-readable REST contract'),
].join('\n')}
`;
