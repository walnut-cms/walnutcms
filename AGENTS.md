## Development Workflow

This project has a Go backend with embedded React frontend. The development workflow is:

### Development Mode
1. Start the Go backend: `make run`
2. Start the Vite frontend dev server: `make dev` (or `cd web && pnpm dev`)
3. Access the app at http://localhost:5173 (Vite proxies `/api` to Go at :8080)

The `ENV` setting is read from `.env` file. In development mode (`ENV=development`), the Go server doesn't serve the frontend - it returns a message directing you to the Vite dev server.

You can never manually create package.json file.
You should never add any packages manually. You should always add them via installation command.
Just because you see some uncommited changes in the git status which was not done by you, doesn't mean you will undo them. 


### Production Build
1. Run `make build` or `make frontend` to build the frontend
2. Vite outputs directly to `internal/embed/dist` (configured in vite.config.ts)
3. Go embeds this folder at compile time for a single binary deployment

### Key Files
- `.env` - Environment configuration (copy from `.env.example`)
- `web/vite.config.ts` - Frontend build outputs to `../internal/embed/dist`
- `internal/embed/embed.go` - Serves embedded frontend in production, fallback in dev
- `scripts/build.sh` - Full build script for production binaries
- `internal/models/` - GORM schema definitions and model tags
- `cmd/schema-loader/main.go` - Atlas schema loader for the current intended models
- `atlas.hcl` - Atlas configuration for schema inspection and migration generation
- `migrations/` - Generated SQL migrations applied by golang-migrate

### Core CMS Requirement
- Keep the core of the CMS running is the first priority. Any crashed plugin or non configured plugin should not affect the core runtime.

## Schema Workflow

Database schema must be code-first.

Source of truth:
1. Define and update schema in GORM models under `internal/models/`
2. Keep schema constraints in code as well: indexes, unique constraints, checks, defaults, nullability, and foreign-key behavior
3. Use Atlas to generate SQL migrations from the model definitions
4. Use golang-migrate to apply the generated SQL migrations

Rules:
- Do not manually write or maintain schema SQL unless there is a tool limitation that is explicitly documented
- Do not use old ad hoc migration accumulation as the schema source of truth
- Do not use GORM `AutoMigrate` as the production migration strategy
- If a DB rule exists, it should be represented in the model/schema definition, not only in generated SQL
- Legacy models that are no longer part of the real schema must not be included in the Atlas schema loader
- The schema has been public since `v1.0.0-beta.1`. Every schema change, however
  small, appends a new Atlas-generated migration with `make schema-diff`
- Never edit, rename, renumber, delete, or regenerate a migration that is on
  `main`, including the two baseline migrations. Fix a mistake with another migration
- Older releases must keep working after a migration, because rollback never
  reverses one. When the safety check flags a migration, add its review to
  `migrations/compatibility.go`

Commands:
- `make schema-inspect` - inspect the SQL Atlas derives from the Go models
- `make schema-diff name=change_name` - generate a migration from model changes
- `make migrate` - apply migrations through the backend migration flow

Expectation:
- When changing schema, update the GORM models first, generate migrations from the tool, and verify the generated SQL rather than hand-authoring migration files.
- Never automatically drop a developer's database, and never ask developers to recreate it for a schema change. `make migrate` must be enough.

## Core Priorities

1. Performance first.
2. Reliability first.
3. Don't make any assumptions. Always confirm before doing any changes.

If a tradeoff is required, choose correctness and robustness over short-term convenience.


## Maintainability

Long term maintainability is a core priority. If you add new functionality, first check if there is shared logic that can be extracted to a separate module. Duplicate logic across multiple files is a code smell and should be avoided. Don't be afraid to change existing code. Don't take shortcuts by just adding local logic to solve a problem. Don't add mock data to solve a problem. Don't change a test file to pass a test unless the change is required for logical reason, and not a shortcut to pass a test. 

## Docs

If you do a change that change how things works or add a feature that should have related documentation, update/add the documentation in docs folder. 

## Commit & PR Guidelines

This repository follows [Conventional Commits](https://www.conventionalcommits.org/).

### PR Title Format

`<type>(<scope>): <title>`

- Title must start with lowercase letter
- Types: `build`, `chore`, `ci`, `docs`, `examples`, `feat`, `fix`, `perf`, `refactor`, `revert`, `style`, `templates`, `test`
- Prefer `feat` for new features, `fix` for bug fixes
- Scopes match package names: `auth`, `storage`, `plugins`, `ui`, `graphql`, `webhooks`, `migrations`, or `deploy`.
- Choose most relevant scope if multiple packages modified, or omit scope entirely

Examples:

- `feat(storage): add support for private buckets`
- `feat(webhooks): add delivery replay`
- `fix(ui): preserve unsaved content fields`
- `feat: add new collection functionality`

### Commit Guidelines

- First commit of branch should follow PR title format
- Subsequent commits should use `chore` without scope unless specific package is being modified
- All commits in a PR are squashed on merge using PR title as commit message
