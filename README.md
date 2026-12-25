# WalnutCMS

WalnutCMS is a self-hosted headless CMS built with Go and React for multi-site content operations. The Go backend embeds the React admin UI for production builds, so the app can be deployed as a single binary backed by PostgreSQL.

## Documentation

The maintained product and developer documentation lives in [`docs/content/docs`](./docs/content/docs).

Start here:

- [Introduction](./docs/content/docs/guides/index.mdx)
- [Quick start](./docs/content/docs/guides/quick-start.mdx)
- [Self-hosting](./docs/content/docs/self-hosting/index.mdx)
- [Environment variables](./docs/content/docs/self-hosting/environment.mdx)
- [API overview](./docs/content/docs/api/index.mdx)
- [Development setup](./docs/content/docs/contributing/development-setup.mdx)
- [Architecture](./docs/content/docs/contributing/architecture.mdx)
- [OpenAPI contract](./openapi.yaml)
- [Roadmap](./docs/content/docs/guides/roadmap.mdx)

## Repository Layout

- [`cmd/server`](./cmd/server) - application entry point
- [`internal`](./internal) - backend models, handlers, services, middleware, and embedding
- [`web`](./web) - React admin UI
- [`docs`](./docs) - documentation app and MDX content
- [`www`](./www) - marketing site
- [`migrations`](./migrations) - generated SQL migrations applied by the backend

## Development

Follow the [development setup guide](./docs/content/docs/contributing/development-setup.mdx)
to install prerequisites and create a local PostgreSQL database. Install the
project dependencies and copy the configuration template from the repository root.

```bash
make deps
cp .env.example .env
```

Set `DATABASE_URL` in `.env`. Run `openssl rand -hex 32` twice and use one
result for `JWT_SECRET` and the other for `APP_ENCRYPTION_KEY`.

For a new instance, apply the migrations and create a one-time owner token.

```bash
make migrate
go run ./cmd/server setup token create
```

Run `make run` and `make dev` in separate terminals. Open
[the setup page](http://localhost:5173/setup) and paste the token to create
your account.

## OpenAPI

The HTTP JSON API contract lives at [`openapi.yaml`](./openapi.yaml) (OpenAPI 3.1).
Use it for REST/admin/plugin client generation. GraphQL operations are defined in
[`internal/graphqlapi/schema.graphqls`](./internal/graphqlapi/schema.graphqls), not as OpenAPI paths.

## Schema changes

Until the first stable deployment, this repository carries one resettable Atlas-generated
baseline under [`migrations/`](./migrations), generated from the GORM models in
[`internal/models/`](./internal/models). The baseline is a fixed pair:
`initial_schema` creates the application schema and `release_compatibility` creates the
migration ledger tables. The migration runner depends on that split, so fold schema
changes into the pair and regenerate both files instead of appending a third migration.
The [schema workflow](./docs/content/docs/contributing/schema-workflow.mdx#the-baseline-migrations)
lists the steps. See also the [repository rules](./AGENTS.md#schema-workflow).

After pulling a baseline change, recreate local databases and development backups.
Do not rely on in-place upgrades of older development schemas. The project does not
auto-drop developer databases. After the first stable deployment, schema changes
will use append-only migrations.

## License

[MIT](./LICENSE) — Copyright (c) 2026 WalnutCMS contributors.
