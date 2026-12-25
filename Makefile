.PHONY: dev build clean frontend backend backend-production backend-linux migrate schema-diff schema-review schema-hash schema-inspect wp-migrator wp-migrator-linux wp-migrator-package ghost-migrator ghost-migrator-linux ghost-migrator-package

# Development - starts Vite frontend
dev:
	@echo "Starting Vite frontend dev server..."
	@echo "Run 'make run' in another terminal for the backend"
	cd web && pnpm dev

# Build everything for production
build:
	@echo "Building CMS..."
	bash scripts/build.sh

# Build frontend only (outputs to internal/embed/dist for embedding)
frontend:
	cd web && pnpm build

# Build backend only
backend:
	mkdir -p build
	go build -o build/walnutcms ./cmd/server

# Build a production backend against already-generated frontend assets.
backend-production:
	bash scripts/build_backend.sh build/walnutcms

# Build for Linux
backend-linux:
	GOOS=linux GOARCH=amd64 bash scripts/build_backend.sh build/walnutcms-linux-amd64
	GOOS=linux GOARCH=arm64 bash scripts/build_backend.sh build/walnutcms-linux-arm64

# Build the WordPress migration sidecar binary
wp-migrator:
	go build -o build/wp-migrator ./cmd/wp-migrator

# Build the migration sidecar for Linux
wp-migrator-linux:
	GOOS=linux GOARCH=amd64 go build -o build/wp-migrator-linux-amd64 ./cmd/wp-migrator

# Build the uploadable sidecar package (build/wp-migrator.cms-plugin.zip)
wp-migrator-package:
	bash scripts/package_wp_migrator.sh

ghost-migrator:
	go build -o build/ghost-migrator ./cmd/ghost-migrator

ghost-migrator-linux:
	GOOS=linux GOARCH=amd64 go build -o build/ghost-migrator-linux-amd64 ./cmd/ghost-migrator

ghost-migrator-package:
	bash scripts/package_ghost_migrator.sh

# Clean build artifacts
clean:
	rm -rf build/
	rm -rf internal/embed/dist/

# Run migrations (requires DATABASE_URL)
migrate:
	go run ./cmd/server migrate

# Generate a new SQL migration from the GORM schema definition, then check it
# for changes that break older releases (see migrations/compatibility.go).
# Usage: make schema-diff name=add_feature
schema-diff:
	@if [ -z "$(name)" ]; then echo "Usage: make schema-diff name=change_name"; exit 1; fi
	bash scripts/atlas_dev.sh migrate diff --env gorm $(name)
	$(MAKE) schema-review

# Fail when a migration has a statement that can break older releases and no
# compatibility review in migrations.Reviews.
schema-review:
	go test ./internal/database -run 'TestEmbeddedMigrationsHaveCompatibilityReviews|TestReleaseMetadataIsPublishable' -count=1

# Recompute Atlas migration directory integrity metadata.
schema-hash:
	atlas migrate hash --env gorm

# Print the current desired SQL schema derived from the Go models.
schema-inspect:
	bash scripts/atlas_dev.sh schema inspect --env gorm --url env://src --format "{{ sql . \"  \" }}"

# Install dependencies
deps:
	go mod download
	cd web && pnpm install

# Run backend server (reads ENV from .env file)
run:
	go run ./cmd/server
