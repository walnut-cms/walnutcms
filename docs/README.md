# WalnutCMS documentation

The documentation is a separate Astro site that uses Fumadocs. It is not embedded in
the Go CMS binary or the Vite admin dashboard. `pnpm build` writes static files to
`docs/dist/`, so the deployed site does not run a Node.js server.

## Install and run

From `docs/`, use Node.js 22.22+ and pnpm:

```bash
pnpm install --frozen-lockfile
pnpm dev
```

The default documentation URL is `http://localhost:3000/docs`. Reuse an existing
development server when one is already running.

## Content and navigation

Each top-level folder is a sidebar tab (`"root": true` in its `meta.json`), with
its own URL prefix:

| Folder | Tab | Audience |
| --- | --- | --- |
| `content/docs/guides` | Guides | Editors and admins using the dashboard |
| `content/docs/self-hosting` | Self-hosting | Operators installing and running an instance |
| `content/docs/plugins` | Plugins | Admins managing plugins, and plugin authors |
| `content/docs/api` | API | Developers integrating with the CMS |
| `content/docs/reference` | API reference | Generated endpoint pages |
| `content/docs/contributing` | Contributing | People working on the CMS itself |

Inside a tab, pages are flat and grouped with `---Section---` separators in
`meta.json`; avoid nested folders, because they collapse in the sidebar. There is
no root page: `/docs` redirects to `/docs/guides`.

Describe what the software does today, in the present tense. Do not write about
release stages, internal reasoning, or future plans in feature pages; planned
work belongs on the roadmap (`guides/roadmap.mdx`). Keep implementation details
(package paths, internal tables, worker mechanics) in the Contributing tab.

`src/lib/source.ts` combines authored MDX and virtual OpenAPI pages in one
Fumadocs source. Both participate in navigation, search, page metadata, and
Markdown/LLM exports. `src/content.config.ts` declares the MDX collection, and
`astro.config.mjs` configures how it is compiled.

## React components

The frame around a page (`src/components/docs.tsx`) is one React island. Components
used in MDX without an import come from one of two files:

- `mdx-static.tsx` renders to HTML at build time and sends no JavaScript. Use it for
  everything that does not react to the reader, and for anything that reads files.
- `mdx-island.tsx` also runs in the browser. Use it only for components with state or
  event handlers, such as the screenshot zoom.

Astro cannot pass JSX as a prop from MDX, so cards take the name of a
[Lucide](https://lucide.dev/icons) icon: `<Card icon="Rocket" ... />`.

## Diagrams and charts

Diagrams and charts are React components in `src/components/viz`, available in every
MDX page without an import. They follow the light and dark themes, and their text
stays selectable and searchable.

- `flow.tsx` draws boxes and arrows (`Flow`) and step lists that reflow on small
  screens (`Pipeline`). A `Flow` is 780 units wide, the width of the docs column, so
  text is not scaled. Each box and step takes an icon from `lucide-react`.
- `charts.tsx` draws bar charts. `api-surface.tsx` counts operations from
  `openapi.yaml` at build time.
- `architecture.tsx` provides the full system map shared by the introduction and
  contributor overview, plus the content delivery diagram in the quick start. The map
  is a grid of icon tiles with short names and no descriptions. Give a new part a step
  and a lane in `tiles` and its lines in `links`; wide and narrow columns both draw
  from those two lists.
- `role-matrix.tsx` mirrors the role defaults in `internal/middleware/rbac.go`, and
  `diagrams.tsx` holds the named diagrams. Update them when the behavior changes.
- `styles.css` defines the `--viz-*` palette. The lavender accent marks what is part of
  WalnutCMS and grey marks everything else, except in the system map, where every
  tile is lavender. Other colors are only for states: workflow
  stages, allowed, and denied. Don't add a color to tell parts apart; use an icon.

Chart only numbers that come from the code or the contract. Do not publish invented
benchmarks.

## Screenshots

`<Screenshot name="..." alt="..." />` shows the light or dark image from
`public/screenshots`. To regenerate them, make sure Docker is running and that Go,
`restic`, `pg_dump`, and the dashboard dependencies are installed, then run this from
`docs/`:

```bash
node scripts/screenshots/cli.mjs all
```

This starts throwaway PostgreSQL and MinIO containers plus the working tree's API and
dashboard on spare ports, seeds two demo sites (Marketing and Docs) through the real
API, captures every screen in both themes, and removes the containers. It does not read your `.env` or
touch a development database. Use `up` to keep a demo running, `capture <names>` to
refresh specific screens against it, and `down` to remove leftover containers.

The marketing site reuses these images and has its own recordings of the same demo.
`film` records them into `www/public/films`, with their chapter times in
`www/src/films.json`. It needs `ffmpeg`. The demo content lives in
`scripts/screenshots/demo-content.mjs`; after changing it, run both `all` and `film`.

The seed also takes two real backups to the demo MinIO, so the Backups page has a
history. Analytics history, webhook results, and the age of the first backup are
written directly to the demo database, because the API cannot backdate them and the
demo endpoints cannot answer.

## OpenAPI reference

The only contract is the repository-root [`openapi.yaml`](../openapi.yaml).
`src/lib/openapi.ts` loads it; the Fumadocs OpenAPI extension generates one virtual
page per operation, grouped by tag under `/docs/reference/endpoints`.
There are no generated MDX files to commit and no copied schema to synchronize.

The documentation serves the same contract at `/openapi.yaml`. Keep the root
contract available when building the docs app; it is resolved from the parent of the
directory the build runs in. Rebuild the documentation (or restart its development
server) after changing the root contract.

`src/components/openapi-page.tsx` configures the endpoint UI and code samples.
Requests from its playground go directly to the API. The API must permit the
docs origin through `allowed_origins`. Admin requests also require signed device
proofs, which the generic playground does not generate. These requirements are
explained on the reference introduction page.

Update the contract against the router, handlers, and request/response types.
The contract uses shared JSON DTO schemas and explicitly describes dynamic content,
settings, forms, plugin options, and GraphQL selections. The Go contract checks
verify route coverage, readable operation metadata, response schema completeness,
handler body requirements, and query parameter names. Backend integration request
helpers validate responses against their matched operation, including status and
content type. These checks do not replace runtime authorization tests.

## Verify changes

From `docs/`:

```bash
pnpm types:check
pnpm lint
pnpm build
```

From the repository root:

```bash
go test ./internal/router -run TestOpenAPI -count=1
go test ./internal/integration -count=1
```

Integration tests use a disposable Docker database, or `TEST_DATABASE_URL` pointing
to an isolated test database. They reset test data; do not use a development database.

Check links, chapter ordering, search results, `/openapi.yaml`, and a generated
endpoint page. Keep behavioral prose aligned with the implementation and link
API concepts to the generated reference instead of maintaining a second schema.

## Routes

| Route | Purpose |
| --- | --- |
| `/docs` | Redirects to `/docs/guides` |
| `/docs/reference` | Generated REST reference entry point |
| `/openapi.yaml` | Downloadable OpenAPI contract |
| `/search-index.json` | Search index, downloaded by the browser on the first search |
| `/llms.txt` | Page index for AI tools, in the [llms.txt](https://llmstxt.org) format |
| `/llms-full.txt` | Every guide in one Markdown file, without the endpoint pages |
| `/docs/<tab>/llms-full.txt` | Every page of one sidebar tab |
| `/docs/reference/llms.txt` | Index of the endpoint pages |
| `/docs/reference/llms-full.txt` | Every endpoint, with the shared schemas once at the end |
| `/robots.txt` | Lets every search engine, AI crawler, and AI agent use the site |
| `/sitemap-index.xml` | Sitemap for search engines |
| `/docs/....md` | Markdown copy of a page. An endpoint includes the schemas it uses |
| `/og/docs/.../image.png` | Social preview image of a page |

All of these are generated by the build. `src/lib/llms.ts` writes the text files, and
`src/lib/markdown.ts` turns MDX into plain Markdown. Handle a new MDX component there if
it wraps text. `src/lib/figures.ts` writes out diagrams and charts from their props. A
figure drawn by hand needs a `text` on its `Figure`, or the build fails.

The site is open to every crawler and AI tool, and all content must be in the HTML that
the build writes, because most of them do not run JavaScript. Do not add `noindex` or
`Disallow` rules.

## Deploy

Cloudflare Workers serves `dist/` as static files, without a Worker script.
`wrangler.jsonc` holds the settings, `public/_redirects` the redirects, and
`public/_headers` the caching, indexing, and cross-origin rules. To try a build the way Cloudflare
serves it, run `pnpm build` and then `pnpm exec wrangler dev`.

The build needs the whole repository, because it reads the root `openapi.yaml`. Rebuild
when `docs/` or `openapi.yaml` changes.

A redirect rule on the `docs.walnutcms.com` zone sends clients that ask for
`text/markdown` to the Markdown copy of a page. It is set in the Cloudflare dashboard,
because `_redirects` cannot match request headers.

See the official [Fumadocs OpenAPI documentation](https://www.fumadocs.dev/docs/integrations/openapi)
and its [Astro guide](https://www.fumadocs.dev/docs/manual-installation/astro)
for the integration APIs.
