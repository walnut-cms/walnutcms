# syntax=docker/dockerfile:1.7

FROM node:22.22-bookworm-slim AS frontend
ENV PNPM_HOME=/pnpm
ENV PATH=$PNPM_HOME:$PATH
RUN corepack enable && corepack prepare pnpm@10 --activate
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN --mount=type=cache,id=pnpm,target=/pnpm/store pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.26.12-bookworm AS backend
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=frontend /src/internal/embed/dist ./internal/embed/dist
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    bash scripts/build_backend.sh /out/walnutcms

# Released restic and Compose binaries keep the Go version they were built with,
# and its known vulnerabilities, until their next release. Building the same
# source here gives them our patched Go and golang.org/x/net.
FROM --platform=$BUILDPLATFORM golang:1.26.12-bookworm AS tools
ENV CGO_ENABLED=0
# restic v0.20.0 and Docker Compose v5.8.1. This runs once for all platforms:
# parallel `go get` runs that share a module cache can leave go.sum incomplete.
RUN --mount=type=cache,target=/go/pkg/mod \
    git init -q /src/restic && cd /src/restic \
    && git fetch -q --depth 1 https://github.com/restic/restic 9c88ff768f10c192dc6a87619a65a16374080e33 \
    && git checkout -q FETCH_HEAD \
    && go get golang.org/x/net@v0.64.0 \
    && git init -q /src/compose && cd /src/compose \
    && git fetch -q --depth 1 https://github.com/docker/compose 60046ef6022f64924562cb01806aaee0353ea5a1 \
    && git checkout -q FETCH_HEAD \
    && go get golang.org/x/net@v0.64.0
ARG TARGETOS
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    cd /src/restic && GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags disable_grpc_modules \
      -ldflags '-s -w' -o /out/restic ./cmd/restic
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    cd /src/compose && GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags e2e \
      -ldflags '-s -w -X github.com/docker/compose/v5/internal.Version=v5.8.1' -o /out/docker-compose ./cmd

# The updater service of a Compose installation switches releases with the
# Docker CLI. Only that service gets the Docker socket; everywhere else these
# two files do nothing.
FROM docker:29.10.2-cli@sha256:cc8dfc3346c62e18fef4a763004e6a4a09edbe23c2796b5a531bc416fea27439 AS docker-cli

# PostgreSQL client 18 supports the bundled PostgreSQL 17 deployment and current
# external servers. Production startup rejects a server newer than these tools.
# Only the client is installed: the postgres image carries a whole server.
FROM debian:bookworm-slim AS runtime
ADD --checksum=sha256:0144068502a1eddd2a0280ede10ef607d1ec592ce819940991203941564e8e76 https://www.postgresql.org/media/keys/ACCC4CF8.asc /usr/share/keyrings/pgdg.asc
RUN chmod 0644 /usr/share/keyrings/pgdg.asc \
    && apt-get update && apt-get install -y --no-install-recommends ca-certificates curl tzdata \
    && echo "deb [signed-by=/usr/share/keyrings/pgdg.asc] https://apt.postgresql.org/pub/repos/apt bookworm-pgdg main" > /etc/apt/sources.list.d/pgdg.list \
    && apt-get update && apt-get install -y --no-install-recommends postgresql-client-18 \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 walnutcms \
    && useradd --system --uid 10001 --gid walnutcms --home-dir /var/lib/walnutcms walnutcms \
    && install -d -o walnutcms -g walnutcms /var/lib/walnutcms/plugins /var/lib/walnutcms/media \
    && install -d -m 0700 -o walnutcms -g walnutcms /var/lib/walnutcms-runner
# Tools go before the application, so an update downloads only the application.
COPY --from=tools /out/restic /usr/local/bin/restic
COPY --from=docker-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=tools /out/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
COPY --from=backend /out/walnutcms /usr/local/bin/walnutcms
# The embedded runner of a single-container install and the plugin-runner
# service both use the directory created for them above; the working
# directory is not writable by the application user.
ENV PLUGIN_RUNNER_DIR=/var/lib/walnutcms-runner
ENV PATH=/usr/lib/postgresql/18/bin:$PATH
ENV LANG=C.UTF-8
USER 10001:10001
WORKDIR /var/lib/walnutcms
EXPOSE 8080 8081
ENTRYPOINT ["/usr/local/bin/walnutcms"]
CMD ["serve"]
