<div align="center">

<a href="https://walnutcms.com"><img src="./logo.svg" width="88" height="88" alt="WalnutCMS logo"></a>

# WalnutCMS

**The open-source, self-hosted headless CMS for running many websites from one dashboard.**

[Website](https://walnutcms.com) · [Documentation](https://docs.walnutcms.com/docs/guides) · [Quick start](https://docs.walnutcms.com/docs/guides/quick-start) · [API reference](https://docs.walnutcms.com/docs/reference) · [Roadmap](https://docs.walnutcms.com/docs/guides/roadmap)

[![CI status](https://github.com/walnut-cms/walnutcms/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/walnut-cms/walnutcms/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/walnut-cms/walnutcms?include_prereleases&label=release&color=7e50b5)](https://github.com/walnut-cms/walnutcms/releases)
[![MIT license](https://img.shields.io/badge/license-MIT-7e50b5)](./LICENSE)

</div>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/public/screenshots/dashboard-dark.webp">
  <img src="./docs/public/screenshots/dashboard-light.webp" alt="WalnutCMS headless CMS dashboard with content totals, entries by status, recent activity, and recent edits">
</picture>

## What is WalnutCMS?

WalnutCMS is a headless content management system (CMS) that you host yourself.
Your team writes, reviews, and publishes in the dashboard, and your websites and
apps fetch the content through a REST or GraphQL API. You choose how to build the
frontend.

One installation can run many sites, each with its own content, media, team, and
API keys. The CMS is a single Go binary with the dashboard built in, and it stores
its data in PostgreSQL.

> [!NOTE]
> WalnutCMS is in beta. The documentation describes what works today, and the
> [roadmap](https://docs.walnutcms.com/docs/guides/roadmap) lists what is planned.

## Features

### Write and publish

- **[Custom content types](https://docs.walnutcms.com/docs/guides/content-types):** design articles, events, products, or anything else in the dashboard, without code.
- **[Editorial workflows](https://docs.walnutcms.com/docs/guides/workflows):** set the steps from draft to published, and who can move content forward.
- **[Drafts and version history](https://docs.walnutcms.com/docs/guides/versions):** keep the live page up while you edit, compare changes, and restore any version.
- **[Scheduled publishing](https://docs.walnutcms.com/docs/guides/scheduling)** and **[draft preview](https://docs.walnutcms.com/docs/guides/preview)** on your real website.
- **[Localization](https://docs.walnutcms.com/docs/guides/localization):** publish in several languages, with a fallback when a translation is missing.
- **[Media library](https://docs.walnutcms.com/docs/guides/media):** folders, alt text, and cropped or resized images.
- **[Forms](https://docs.walnutcms.com/docs/guides/forms):** collect responses from your websites, send email notifications, and export to CSV.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/public/screenshots/content-editor-dark.webp">
  <img src="./docs/public/screenshots/content-editor-light.webp" alt="WalnutCMS rich text editor showing an article draft with scheduling and publishing controls">
</picture>

### Build and connect

- **[REST](https://docs.walnutcms.com/docs/api/public-content) and [GraphQL](https://docs.walnutcms.com/docs/api/graphql) content APIs:** choose for each site whether they are open or need an API key.
- **[Webhooks](https://docs.walnutcms.com/docs/guides/webhooks):** signed notifications with automatic retries when content changes, for example to rebuild a site when an article goes live.
- **[Built-in MCP server](https://docs.walnutcms.com/docs/guides/ai-apps):** let AI apps such as Claude or ChatGPT search and draft content, within the permissions you give them.
- **[AI writing help](https://docs.walnutcms.com/docs/guides/ai-writing):** get suggestions from OpenAI in the editor, and review each one before it is applied.
- **[Plugins](https://docs.walnutcms.com/docs/plugins):** built-in integrations for email, AI, and backups, plus isolated add-ons that run outside the CMS and can only do what you approve.

### Run and protect

- **[Many sites, one installation](https://docs.walnutcms.com/docs/guides/sites):** give people access to only the sites they work on.
- **[Roles and permissions](https://docs.walnutcms.com/docs/guides/users-and-roles):** five built-in roles, or create your own.
- **[Two-factor authentication](https://docs.walnutcms.com/docs/guides/account-security)** and an **[audit log](https://docs.walnutcms.com/docs/guides/audit-log)** of who changed what.
- **[Storage you choose](https://docs.walnutcms.com/docs/self-hosting/storage):** Cloudflare R2, AWS S3, S3-compatible storage, or your server's disk.
- **[Scheduled backups](https://docs.walnutcms.com/docs/self-hosting/backups)** and **[updates you can roll back](https://docs.walnutcms.com/docs/self-hosting/updates)**, managed from the dashboard.

## Install

On a Linux server, run:

```bash
curl -fsSLO https://get.walnutcms.com/install.sh && sudo bash install.sh
```

The script sets up WalnutCMS with Docker Compose, or directly on Debian and
Ubuntu without containers. It can also set up PostgreSQL and HTTPS for you. When
it finishes, it prints a link and a one-time token to create the owner account.

| Install method | Best for |
|---|---|
| [Install script](https://docs.walnutcms.com/docs/self-hosting/install-script) | Most servers (recommended) |
| [Docker Compose](https://docs.walnutcms.com/docs/self-hosting/docker-compose) | Setting up the containers yourself |
| [Linux with systemd](https://docs.walnutcms.com/docs/self-hosting/linux) | Debian or Ubuntu without containers |
| [Kubernetes with Helm](https://docs.walnutcms.com/docs/self-hosting/kubernetes) | Kubernetes clusters (experimental) |

To try it on your own computer, follow the
[quick start](https://docs.walnutcms.com/docs/guides/quick-start).

## Use your content anywhere

Any website, mobile app, or static site generator that can make an HTTP request
can use WalnutCMS, including Next.js, Astro, Nuxt, and SvelteKit.

Fetch the latest articles with REST:

```js
const res = await fetch(
  'https://cms.example.com/api/v1/my-site/content/article?limit=10'
);
const { data } = await res.json();
```

Or with GraphQL, once you turn it on for the site:

```graphql
query RecentArticles {
  publicContent(typeKey: "article", limit: 10) {
    items {
      slug
      displayTitle
      publishedAt
      fields
    }
  }
}
```

See the [content API guide](https://docs.walnutcms.com/docs/api/public-content) for
filtering, languages, forms, and draft preview.

## Move from WordPress or Ghost

Import your posts, tags, and images from a
[WordPress export](https://docs.walnutcms.com/docs/guides/wordpress) or a
[Ghost export or backup](https://docs.walnutcms.com/docs/guides/ghost). You can
run an import again without creating duplicates.

## Documentation

- [Guides](https://docs.walnutcms.com/docs/guides): create content types, write, publish, and manage sites and people
- [Self-hosting](https://docs.walnutcms.com/docs/self-hosting): install, configure, back up, and update
- [API guides](https://docs.walnutcms.com/docs/api) and [API reference](https://docs.walnutcms.com/docs/reference), with an [OpenAPI 3.1 file](./openapi.yaml)
- [Plugins](https://docs.walnutcms.com/docs/plugins): built-in plugins, and how to build your own

## Contributing

Found a bug or have an idea?
[Open an issue](https://github.com/walnut-cms/walnutcms/issues).

To work on the code, start with the
[development setup](https://docs.walnutcms.com/docs/contributing/development-setup).
WalnutCMS is built with Go, PostgreSQL, React, and TypeScript, and the
[architecture guide](https://docs.walnutcms.com/docs/contributing/architecture)
explains how the parts fit together.

## License

WalnutCMS is free and open source under the [MIT license](./LICENSE).
