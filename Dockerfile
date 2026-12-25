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

# Backups use a pinned restic release; distribution packages are too old.
FROM debian:bookworm-slim AS restic
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends bzip2 ca-certificates curl \
    && rm -rf /var/lib/apt/lists/* \
    && case "$TARGETARCH" in \
         amd64) sum=0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7 ;; \
         arm64) sum=1188daded239bccb5952a01d2ad33e77a0d3dc34f9d9fc1e7fdda618d44938ef ;; \
         *) echo "restic: unsupported architecture '$TARGETARCH'" >&2; exit 1 ;; \
       esac \
    && curl -fsSLo /tmp/restic.bz2 "https://github.com/restic/restic/releases/download/v0.20.0/restic_0.20.0_linux_${TARGETARCH}.bz2" \
    && echo "$sum  /tmp/restic.bz2" | sha256sum -c - \
    && bunzip2 -c /tmp/restic.bz2 > /usr/local/bin/restic \
    && chmod 0755 /usr/local/bin/restic \
    && /usr/local/bin/restic version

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
COPY --from=restic /usr/local/bin/restic /usr/local/bin/restic
COPY --from=docker-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker-cli /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-compose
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
