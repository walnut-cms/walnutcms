// Captures dashboard screens in both themes and writes WebP files to
// docs/public/screenshots. Pass screen names to refresh only those.
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { launchBrowser } from './browser.mjs';
import { sites } from './demo-content.mjs';
import { owner, readState, repoRoot, urls } from './env.mjs';

const outDir = path.join(repoRoot, 'docs/public/screenshots');
const manifestPath = path.join(repoRoot, 'docs/src/screenshots.json');
const viewport = { width: 1360, height: 850 };
const deviceScaleFactor = 1.5;
const themes = ['light', 'dark'];

const settle = async (page) => {
  await page.waitForLoadState('networkidle').catch(() => undefined);
  await page.waitForTimeout(500);
};

// `path` may depend on seeded IDs. `before` drives the UI into the wanted state.
const screens = (seeded) => [
  { name: 'setup', path: '/setup', anonymous: true },
  { name: 'dashboard', path: '/' },
  { name: 'analytics', path: '/analytics', tall: 1500 },
  { name: 'content-list', path: '/content/article' },
  { name: 'content-editor', path: `/content/article/${seeded.entryIds?.water}` },
  {
    name: 'version-history',
    path: `/content/article/${seeded.entryIds?.ridge}`,
    before: async (page) => {
      await page.getByRole('button', { name: 'Show version history' }).click();
      await page.getByRole('tab', { name: /compare/i }).click();
      await settle(page);
      // The two newest versions are the same text, because publishing records a
      // version. Compare against the first draft instead.
      await page.getByText('Base version').locator('..').getByRole('combobox').click();
      await page.getByRole('option', { name: 'Version 1', exact: true }).click();
      await settle(page);
      await page.getByRole('button', { name: 'View diff' }).click();
      await settle(page);
    },
  },
  { name: 'content-types', path: '/content-types' },
  { name: 'content-type-editor', path: '/content-types/event' },
  { name: 'taxonomies', path: '/taxonomies' },
  { name: 'workflows', path: '/workflows', tall: 1250 },
  { name: 'assets', path: '/assets' },
  {
    name: 'image-editor',
    path: '/assets',
    before: async (page) => {
      await page.locator('main img').first().click();
      await settle(page);
      await page.getByRole('button', { name: 'Edit image' }).first().click();
      await settle(page);
    },
  },
  { name: 'forms', path: '/forms' },
  { name: 'form-responses', path: `/forms/${seeded.formIds?.contact}` },
  { name: 'form-editor', path: `/forms/${seeded.formIds?.contact}/edit` },
  {
    name: 'form-emails',
    path: `/forms/${seeded.formIds?.contact}/edit`,
    tall: 1240,
    before: async (page) => {
      await page.getByRole('heading', { name: 'Emails' }).evaluate((heading) => heading.scrollIntoView({ block: 'start' }));
      await settle(page);
    },
  },
  { name: 'webhooks', path: '/webhooks' },
  { name: 'webhook-editor', path: `/webhooks/${seeded.webhookIds?.[0]}` },
  { name: 'archive', path: '/archive' },
  { name: 'audit-log', path: '/audit' },
  { name: 'users', path: '/users' },
  { name: 'roles', path: '/roles', tall: 1250 },
  { name: 'sites', path: '/sites' },
  { name: 'site-settings', path: `/sites/${seeded.siteId}/api` },
  { name: 'settings', path: '/settings' },
  { name: 'settings-api', path: '/settings/api', tall: 1300 },
  { name: 'settings-backups', path: '/settings/backups', tall: 2000 },
  { name: 'plugins', path: '/plugins', tall: 1100 },
  { name: 'account-security', path: '/account/security' },
];

async function toWebp(converter, png) {
  const dataUrl = await converter.evaluate(async (base64) => {
    const image = new Image();
    image.src = `data:image/png;base64,${base64}`;
    await image.decode();
    const canvas = document.createElement('canvas');
    canvas.width = image.naturalWidth;
    canvas.height = image.naturalHeight;
    canvas.getContext('2d').drawImage(image, 0, 0);
    return canvas.toDataURL('image/webp', 0.86);
  }, png.toString('base64'));
  return Buffer.from(dataUrl.split(',')[1], 'base64');
}

export async function signIn(page) {
  await page.goto(`${urls.web}/login`);
  await page.getByLabel('Email').fill(owner.email);
  await page.getByLabel('Password', { exact: true }).fill(owner.password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await page.waitForURL(`${urls.web}/`);
  await settle(page);
}

export async function chooseSite(page) {
  const { name } = sites[0];
  const switcher = page.locator('aside').getByRole('combobox');
  if (!(await switcher.isVisible().catch(() => false))) return;
  if (((await switcher.textContent()) ?? '').includes(name)) return;
  await switcher.click();
  await page.getByRole('option', { name, exact: true }).click();
  await settle(page);
}

export async function capture(names = []) {
  mkdirSync(outDir, { recursive: true });
  const seeded = readState().seeded ?? {};
  const requested = new Set(names);
  // The setup screen exists only before the first owner is claimed.
  const claimed = Boolean(seeded.siteId);
  const selected = screens(seeded)
    .filter((screen) => (requested.size ? requested.has(screen.name) : true))
    .filter((screen) => !(screen.anonymous && claimed));

  const manifest = existsSync(manifestPath) ? JSON.parse(readFileSync(manifestPath, 'utf8')) : {};

  const browser = await launchBrowser();
  const context = await browser.newContext({ viewport, deviceScaleFactor });
  const page = await context.newPage();
  const converter = await context.newPage();
  await converter.goto('about:blank');
  page.on('pageerror', (error) => console.warn('page error:', error.message));

  const needsAuth = selected.some((screen) => !screen.anonymous);
  if (needsAuth) {
    await signIn(page);
    await chooseSite(page);
  } else {
    await page.goto(`${urls.web}/setup`);
  }

  const failures = [];
  for (const theme of themes) {
    await page.evaluate((value) => localStorage.setItem('cms_theme', value), theme);
    for (const screen of selected) {
      try {
        await page.setViewportSize(screen.tall ? { width: viewport.width, height: screen.tall } : viewport);
        await page.goto(`${urls.web}${screen.path}`);
        await settle(page);
        if (screen.before) await screen.before(page);
        await page.evaluate(() => document.activeElement?.blur());
        await page.mouse.move(0, 0);
        await page.waitForTimeout(250);
        const png = await page.screenshot({ animations: 'disabled' });
        const file = path.join(outDir, `${screen.name}-${theme}.webp`);
        writeFileSync(file, await toWebp(converter, png));
        const size = page.viewportSize();
        manifest[screen.name] = {
          width: Math.round(size.width * deviceScaleFactor),
          height: Math.round(size.height * deviceScaleFactor),
        };
        console.log(`captured ${path.basename(file)}`);
      } catch (error) {
        failures.push(`${screen.name} (${theme}): ${error.message.split('\n')[0]}`);
      }
    }
  }
  await browser.close();
  const sorted = Object.fromEntries(Object.entries(manifest).sort(([a], [b]) => a.localeCompare(b)));
  writeFileSync(manifestPath, `${JSON.stringify(sorted, null, 2)}\n`);
  if (failures.length) {
    throw new Error(`Capture failures:\n${failures.join('\n')}`);
  }
}
