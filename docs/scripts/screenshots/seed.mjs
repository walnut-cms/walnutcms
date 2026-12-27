// Seeds the disposable environment through the real HTTP API. Only history that
// the API cannot backdate (analytics rollups and timestamps) is adjusted in SQL.
import { createHash, randomUUID, webcrypto } from 'node:crypto';
import { launchBrowser } from './browser.mjs';
import {
  articles, categories, docsArticles, eventType, events, forms, landscapeSvg, mediaItems, releaseNotes, releaseNoteType,
  sites, staff, tags, webhooks,
} from './demo-content.mjs';
import { backupBucket, buckets, minioCredentials, owner, psql, serverCommand, urls, writeState } from './env.mjs';

const { subtle } = webcrypto;
const base64url = (value) => Buffer.from(value).toString('base64url');

class Client {
  constructor(label) {
    this.label = label;
  }

  async enroll() {
    this.keys = await subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, false, ['sign', 'verify']);
    const jwk = await subtle.exportKey('jwk', this.keys.publicKey);
    return {
      device_name: `Docs seed (${this.label})`,
      device_public_key: { kty: 'EC', crv: 'P-256', x: jwk.x, y: jwk.y },
      response_mode: 'token',
    };
  }

  adopt(data) {
    this.token = data.token;
    this.session = data.session;
    if (!this.token || !this.session) {
      throw new Error(`Sign-in response had no token session: ${JSON.stringify(data)}`);
    }
  }

  async proof(method, target) {
    const header = base64url(JSON.stringify({ typ: 'cms-device-proof+jwt', alg: 'ES256', kid: this.session.key_thumbprint }));
    const payload = base64url(JSON.stringify({
      sid: this.session.id,
      jti: randomUUID(),
      iat: Math.floor(Date.now() / 1000),
      m: method,
      u: target,
      ath: createHash('sha256').update(this.token).digest('base64url'),
    }));
    const input = `${header}.${payload}`;
    const signature = await subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, this.keys.privateKey, new TextEncoder().encode(input));
    return `${input}.${base64url(new Uint8Array(signature))}`;
  }

  async request(method, target, body, { raw } = {}) {
    const headers = {};
    if (this.session) {
      headers['X-CMS-Device-Proof'] = await this.proof(method, target);
      headers.Authorization = `Bearer ${this.token}`;
    }
    if (body !== undefined && !raw) headers['Content-Type'] = 'application/json';
    const response = await fetch(`${urls.api}${target}`, {
      method,
      headers,
      body: body === undefined ? undefined : raw ? body : JSON.stringify(body),
    });
    const text = await response.text();
    let parsed;
    try {
      parsed = text ? JSON.parse(text) : {};
    } catch {
      parsed = { text };
    }
    if (!response.ok) {
      throw new Error(`${method} ${target} -> ${response.status}: ${text.slice(0, 400)}`);
    }
    return parsed.data ?? parsed;
  }

  get = (target) => this.request('GET', target);
  post = (target, body) => this.request('POST', target, body);
  put = (target, body) => this.request('PUT', target, body);
}

async function claimOwner() {
  const token = await serverCommand('setup', 'token', 'create', '--quiet');
  const claimant = new Client('claim');
  await claimant.request('POST', '/api/setup/claim', {
    token: token.split(/\s+/).pop(),
    email: owner.email,
    password: owner.password,
    name: owner.name,
    ...(await claimant.enroll()),
  });
  // The claim always answers with a browser cookie, so sign in again for a token.
  return signIn(owner.email, owner.password, 'owner');
}

async function signIn(email, password, label) {
  const client = new Client(label);
  const device = await client.enroll();
  client.adopt(await client.request('POST', '/api/auth/login', { email, password, ...device }));
  return client;
}

async function renderImages() {
  const browser = await launchBrowser();
  const page = await browser.newPage({ viewport: { width: 1600, height: 1067 } });
  const images = [];
  for (const [index, item] of mediaItems.entries()) {
    await page.setContent(`<!doctype html><body style="margin:0">${landscapeSvg(index)}</body>`);
    images.push({ ...item, bytes: await page.screenshot({ type: 'jpeg', quality: 86 }) });
  }
  await browser.close();
  return images;
}

async function uploadImage(client, siteId, image, folderId) {
  const form = new FormData();
  form.append('file', new Blob([image.bytes], { type: 'image/jpeg' }), image.file);
  form.append('alt_text', image.alt);
  form.append('caption', image.caption);
  if (folderId) form.append('folder_id', folderId);
  return client.request('POST', `/api/admin/${siteId}/assets`, form, { raw: true });
}

async function createEntry(client, siteId, typeKey, payload) {
  return (await client.post(`/api/admin/${siteId}/content/${typeKey}`, payload)).entry;
}

async function transition(client, siteId, typeKey, entry, key, extra = {}) {
  return client.post(`/api/admin/${siteId}/content/${typeKey}/${entry.id}/transitions/${key}`, {
    base_version_id: entry.draft_version_id,
    ...extra,
  });
}

function articleDocument(article, assetIds, revision = 0) {
  const document = {
    title: article.title,
    excerpt: revision > 0 && article.draftExcerpt ? article.draftExcerpt : article.excerpt,
    content: article.document,
  };
  if (article.metaDescription) document.meta_description = article.metaDescription;
  if (article.image !== undefined) document.featured_image = assetIds[article.image];
  return document;
}

async function seedMarketing(owner_, clients, primarySite) {
  const siteId = primarySite.id;
  const admin = `/api/admin/${siteId}`;

  const categoryIds = {};
  for (const name of categories) {
    categoryIds[name] = (await owner_.post(`${admin}/taxonomies/categories/terms`, { name })).id;
  }
  const tagIds = {};
  for (const name of tags) {
    tagIds[name] = (await owner_.post(`${admin}/taxonomies/tags/terms`, { name })).id;
  }

  const images = await renderImages();
  const assetIds = [];
  for (const image of images) {
    assetIds.push((await uploadImage(owner_, siteId, image)).id);
  }

  await owner_.post(`${admin}/content-types`, eventType);

  const formIds = {};
  for (const form of forms) {
    const created = await owner_.post(`${admin}/forms`, {
      name: form.name,
      slug: form.slug,
      description: form.description,
      is_active: true,
      schema: form.schema,
      settings: form.settings,
    });
    formIds[form.slug] = created.id;
    for (const response of form.responses) {
      const submission = await fetch(`${urls.api}/api/v1/${siteId}/form/${form.slug}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'User-Agent': 'Mozilla/5.0 (Windows NT 10.0) Chrome/126.0', Referer: `https://${primarySite.domain}/contact` },
        body: JSON.stringify(response),
      });
      if (!submission.ok) throw new Error(`Form submission failed: ${submission.status} ${await submission.text()}`);
    }
    // Set after the submissions, so the demo has no emails to send.
    if (form.email) await owner_.put(`${admin}/forms/${created.id}`, { email: form.email });
  }

  const webhookIds = [];
  for (const webhook of webhooks) {
    const created = await owner_.post(`${admin}/webhooks`, {
      ...webhook,
      status: 'active',
      payload_mode: 'full',
      log_retention_days: 30,
      filters: {},
      headers: [],
    });
    webhookIds.push(created.endpoint?.id ?? created.id);
  }

  const apiKey = await owner_.post(`/api/admin/sites-management/${siteId}/api-keys`, { name: 'Marketing website' });
  const appKey = await owner_.post(`/api/admin/sites-management/${siteId}/api-keys`, { name: 'Mobile app' });

  const entryIds = {};
  for (const article of articles) {
    const author = clients[article.author] ?? owner_;
    const taxonomy = {
      categories: [categoryIds[article.category]],
      tags: article.tags.map((name) => tagIds[name]),
    };
    let entry = await createEntry(author, siteId, 'article', {
      document: articleDocument(article, assetIds),
      taxonomy_term_ids: taxonomy,
    });
    entryIds[article.key] = entry.id;

    for (let revision = 1; revision < (article.revisions ?? 1); revision += 1) {
      const document = articleDocument(article, assetIds);
      document.excerpt = `${article.excerpt}${revision === 1 ? '' : ' Updated after a second visit.'}`;
      if (revision === 1) {
        document.content = {
          ...article.document,
          content: [
            ...article.document.content,
            { type: 'paragraph', content: [{ type: 'text', text: 'Thanks to the wardens who checked these notes on the ground.' }] },
          ],
        };
      }
      const updated = await author.put(`${admin}/content/article/${entry.id}`, {
        base_version_id: entry.draft_version_id,
        document,
        taxonomy_term_ids: taxonomy,
      });
      entry = updated.entry;
    }

    if (article.stage === 'published') {
      await transition(clients.editor, siteId, 'article', entry, 'publish_from_draft');
    } else if (article.stage === 'in_review') {
      await transition(author, siteId, 'article', entry, 'submit_for_review');
    } else if (article.stage === 'scheduled') {
      const scheduledAt = new Date(Date.now() + article.scheduledInDays * 864e5).toISOString();
      await transition(clients.editor, siteId, 'article', entry, 'schedule_from_draft', { scheduled_at: scheduledAt });
    } else if (article.stage === 'archived') {
      await clients.editor.post(`${admin}/content/article/${entry.id}/archive`, {});
    }
  }

  for (const event of events) {
    const startsAt = new Date(Date.now() + event.days * 864e5).toISOString();
    const entry = await createEntry(owner_, siteId, 'event', {
      document: {
        title: event.title,
        summary: event.summary,
        starts_at: startsAt,
        capacity: event.capacity,
        difficulty: event.difficulty,
        booking_open: true,
      },
      taxonomy_term_ids: {},
    });
    await transition(clients.editor, siteId, 'event', entry, 'publish_from_draft');
  }

  return {
    entryIds,
    formIds,
    webhookIds,
    assetIds,
    apiKeyIds: [apiKey.api_key?.id ?? apiKey.id, appKey.api_key?.id ?? appKey.id],
  };
}

// Docs gets its own content type and articles, so switching sites shows different
// content.
async function seedDocs(client, site) {
  const admin = `/api/admin/${site.id}`;
  await client.post(`${admin}/content-types`, releaseNoteType);
  for (const article of docsArticles) {
    const entry = await createEntry(client, site.id, 'article', {
      document: articleDocument(article, []),
      taxonomy_term_ids: {},
    });
    if (article.stage === 'published') await transition(client, site.id, 'article', entry, 'publish_from_draft');
    if (article.stage === 'in_review') await transition(client, site.id, 'article', entry, 'submit_for_review');
  }
  for (const note of releaseNotes) {
    const entry = await createEntry(client, site.id, releaseNoteType.key, { document: note, taxonomy_term_ids: {} });
    await transition(client, site.id, releaseNoteType.key, entry, 'publish_from_draft');
  }
}

// Analytics reports the last 90 days. The rollup is written per process per
// minute, so a believable history can only be inserted directly.
async function backfillHistory(siteId, apiKeyIds) {
  const [webKey, appKey] = apiKeyIds;
  await psql(`
    INSERT INTO api_usage_hourly (site_id, hour, protocol, type_key, api_key_id, status_class, requests, cache_hits, duration_ms)
    SELECT '${siteId}', h, s.protocol, s.type_key, s.key_id, s.status_class,
           req, floor(req * s.hit_ratio)::bigint, (req * s.avg_ms)::bigint
    FROM generate_series(date_trunc('hour', now()) - interval '89 days', date_trunc('hour', now()), interval '1 hour') AS h
    CROSS JOIN (VALUES
      ('rest',    'article', '${webKey}', 2, 150, 0.82, 34),
      ('rest',    'event',   '${webKey}', 2,  34, 0.74, 41),
      ('rest',    'article', '${appKey}', 2,  58, 0.66, 38),
      ('graphql', '',        '${appKey}', 2,  44, 0.00, 52),
      ('rest',    '',        '${webKey}', 4,   3, 0.00, 11),
      ('rest',    '',        '${webKey}', 5,   1, 0.00, 96)
    ) AS s(protocol, type_key, key_id, status_class, weight, hit_ratio, avg_ms)
    CROSS JOIN LATERAL (
      SELECT GREATEST(1, floor(
        s.weight
        * (1.0 + 0.55 * sin(extract(hour FROM h) / 24.0 * 2 * pi() - 1.6))
        * (CASE WHEN extract(isodow FROM h) IN (6, 7) THEN 1.25 ELSE 1.0 END)
        * (0.82 + 0.36 * random())
        * (1.0 + (89 - extract(epoch FROM (now() - h)) / 86400.0) / 180.0)
      ))::bigint AS req
    ) AS r
    ON CONFLICT DO NOTHING;
  `);

  // Spread the seeded publications, uploads, and form responses over the window.
  await psql(`
    UPDATE content_entries SET published_at = now() - (random() * interval '28 days')
    WHERE site_id = '${siteId}' AND published_version_id IS NOT NULL;
    UPDATE assets SET created_at = now() - (random() * interval '26 days') WHERE site_id = '${siteId}';
    INSERT INTO form_responses (form_id, site_id, payload, meta, is_spam, submitted_at)
    SELECT form_id, site_id, payload, meta, (g % 9 = 0), now() - (random() * interval '29 days')
    FROM form_responses, generate_series(1, 7) AS g
    WHERE site_id = '${siteId}';
    UPDATE form_responses SET submitted_at = now() - (random() * interval '20 days') WHERE site_id = '${siteId}' AND submitted_at > now() - interval '1 hour';
  `);
}

// Turns on password-protected backups to the demo MinIO and takes two real
// backups, so the settings page shows the password section and a history.
async function seedBackups(client) {
  await client.put('/api/admin/backups/config', {
    enabled: true,
    provider: 's3',
    endpoint: urls.minio,
    bucket: backupBucket,
    region: 'us-east-1',
    prefix: 'backups',
    access_key: minioCredentials.accessKey,
    secret_key: minioCredentials.secretKey,
    schedule_value: 24,
    schedule_unit: 'hours',
    retention_value: 30,
    retention_unit: 'days',
    encryption_enabled: true,
    encryption_password: 'demo-backup-password-only',
  });
  const ids = [];
  for (let index = 0; index < 2; index += 1) {
    const { id } = await client.post('/api/admin/backups', {});
    const deadline = Date.now() + 180_000;
    let run;
    do {
      await new Promise((resolve) => setTimeout(resolve, 1000));
      run = await client.get(`/api/admin/backups/${id}`);
    } while (['pending', 'running'].includes(run.status) && Date.now() < deadline);
    if (run.status !== 'succeeded') {
      throw new Error(`Backup ${id} ended as ${run.status}: ${run.error_message ?? ''}. Backups need restic and pg_dump on PATH.`);
    }
    ids.push(id);
  }
  // Two backups seconds apart look odd in the history; make the first one a day old.
  await psql(`
    UPDATE backup_runs SET created_at = created_at - interval '1 day', started_at = started_at - interval '1 day',
      completed_at = completed_at - interval '1 day', retention_expires_at = retention_expires_at - interval '1 day'
    WHERE id = '${ids[0]}';
  `);
}

// Turned on last: the seed creates accounts, and those would send invitations.
async function setUpEmail(client) {
  await client.put('/api/admin/plugins/email.aws_ses/config', {
    provider: 'aws_ses',
    region: 'us-east-1',
    from_email: 'noreply@example.com',
    from_name: 'Company',
    access_key_id: 'demo',
    secret_access_key: 'demo',
  });
  await client.put('/api/admin/plugins/email.aws_ses', { enabled: true });
}

// Demo endpoints use reserved .example hosts that cannot answer, so record the
// real deliveries the seed produced as successful. The running worker still
// dispatches every event first.
async function markWebhooksDelivered(siteId) {
  const pending = async () => Number(await psql(`
    SELECT COUNT(*) FROM webhook_outbox_events WHERE site_id = '${siteId}' AND dispatched_at IS NULL
  `));
  const deadline = Date.now() + 60_000;
  while ((await pending()) > 0 && Date.now() < deadline) {
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
  await psql(`
    UPDATE webhook_deliveries d
    SET status = 'succeeded', attempt_count = 1, last_http_status = 200,
        last_duration_ms = (60 + random() * 240)::bigint, last_error_code = '', last_error_message = '',
        succeeded_at = now() - (random() * interval '3 hours'), failed_at = NULL,
        locked_by = '', locked_until = NULL
    FROM webhook_endpoints e
    WHERE d.webhook_endpoint_id = e.id AND e.site_id = '${siteId}';
    UPDATE webhook_endpoints SET last_success_at = now() - (random() * interval '1 hour'), last_failure_at = NULL
    WHERE site_id = '${siteId}';
  `);
}

export async function seed({ backups = true } = {}) {
  console.log('Claiming the first owner...');
  const ownerClient = await claimOwner();

  console.log('Creating sites...');
  for (const [index, site] of sites.entries()) {
    await ownerClient.post('/api/admin/sites-management', {
      id: site.id,
      name: site.name,
      domain: site.domain,
      description: site.description,
      storage_provider: 's3',
      s3_bucket: buckets[index],
      s3_access_key: minioCredentials.accessKey,
      s3_secret_key: minioCredentials.secretKey,
      s3_region: 'us-east-1',
      s3_endpoint: urls.minio,
      cloudfront_url: `${urls.minio}/${buckets[index]}`,
    });
  }

  console.log('Creating staff...');
  const primarySite = sites[0];
  const password = 'demo-screenshots-only-2';
  const clients = {};
  for (const person of staff) {
    await ownerClient.post('/api/admin/users', {
      email: person.email,
      name: person.name,
      password,
      role: person.role,
      site_id: primarySite.id,
    });
  }
  await psql(`UPDATE users SET must_change_password = FALSE WHERE email LIKE '%@example.com'`);
  for (const person of staff.filter((p) => ['editor', 'author', 'author2'].includes(p.key))) {
    clients[person.key] = await signIn(person.email, password, person.key);
  }

  console.log('Seeding content through the API...');
  const seeded = await seedMarketing(ownerClient, clients, primarySite);

  console.log('Backfilling analytics history...');
  await backfillHistory(primarySite.id, seeded.apiKeyIds);
  await markWebhooksDelivered(primarySite.id);

  console.log('Seeding the second site...');
  await seedDocs(ownerClient, sites[1]);

  if (backups) {
    console.log('Taking backups...');
    await seedBackups(ownerClient);
  }
  await setUpEmail(ownerClient);
  await psql(`UPDATE users SET last_login_at = now() - (random() * interval '6 days') WHERE email LIKE '%@example.com'`);

  writeState({ seeded: { ...seeded, siteId: primarySite.id } });
  console.log('Seed complete.');
}
