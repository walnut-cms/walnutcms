import { expect, test, type Page } from '@playwright/test';

const baseApiUrl = process.env.E2E_API_BASE_URL || 'http://127.0.0.1:8080';
const superAdminEmail = process.env.E2E_SUPER_ADMIN_EMAIL || 'super@example.com';
const superAdminPassword = process.env.E2E_SUPER_ADMIN_PASSWORD || 'correct-horse-battery';

function sidebarLink(page: Page, name: string) {
  return page.locator('aside').getByRole('link', { name, exact: true });
}

async function selectSite(page: Page, name: string) {
  const siteSwitcher = page.locator('aside').getByRole('combobox');
  await expect(siteSwitcher).toBeVisible();

  const currentValue = (await siteSwitcher.textContent()) || '';
  if (currentValue.includes(name)) {
    return;
  }

  await siteSwitcher.click();
  await page.getByRole('option', { name }).click();
  await expect(siteSwitcher).toContainText(name);
}

async function waitForEntrySave(page: Page, method: 'POST' | 'PUT') {
  const response = await page.waitForResponse((response) => {
    const request = response.request();
    const pathname = new URL(request.url()).pathname;

    return (
      request.method() === method &&
      /^\/api\/admin\/[^/]+\/content\/article(?:\/[^/]+)?$/.test(pathname)
    );
  });

  if (!response.ok()) {
    throw new Error(
      `Entry save failed with ${response.status()}: ${await response.text()}`,
    );
  }
}

async function waitForEntryArchive(page: Page) {
  const response = await page.waitForResponse((response) => {
    const request = response.request();
    const pathname = new URL(request.url()).pathname;

    return (
      request.method() === 'POST' &&
      /^\/api\/admin\/[^/]+\/content\/article\/[^/]+\/archive$/.test(pathname)
    );
  });

  if (!response.ok()) {
    throw new Error(
      `Entry archive failed with ${response.status()}: ${await response.text()}`,
    );
  }
}

async function login(page: Page) {
  await page.goto('/content/article');
  // Protected routes send signed-out users to login with a return path.
  await expect(page).toHaveURL(/\/login\?next=%2Fcontent%2Farticle$/);

  await page.getByLabel('Email').fill(superAdminEmail);
  await page.getByLabel('Password', { exact: true }).fill(superAdminPassword);
  await page.getByRole('button', { name: 'Sign in' }).click();

  await expect(page).toHaveURL(/\/content\/article$/);
  await expect(sidebarLink(page, 'Dashboard')).toBeVisible();
}

async function confirmReauthenticationIfShown(page: Page) {
  const heading = page.getByRole('heading', { name: 'Confirm it’s you' });
  if (await heading.isVisible({ timeout: 2_000 }).catch(() => false)) {
    await page.getByLabel('Password', { exact: true }).fill(superAdminPassword);
    await page.getByRole('button', { name: 'Confirm', exact: true }).click();
  }
}

test.describe.configure({ mode: 'serial' });

test('logs in and reaches protected routes', async ({ page }) => {
  await login(page);

  await sidebarLink(page, 'Article').click();
  await expect(page).toHaveURL(/\/content\/article$/);
  await expect(page.getByRole('heading', { name: 'Article' })).toBeVisible();
});

test('persists selected site across navigation and reloads', async ({ page }) => {
  await login(page);

  await selectSite(page, 'Secondary Site');

  const siteSwitcher = page.locator('aside').getByRole('combobox');
  await expect(siteSwitcher).toContainText('Secondary Site');

  await sidebarLink(page, 'Article').click();
  await expect(
    page.getByText('No entries found for this content type yet.'),
  ).toBeVisible();

  await page.reload();
  await expect(page.locator('aside').getByRole('combobox')).toContainText('Secondary Site');
  await expect(
    page.getByText('No entries found for this content type yet.'),
  ).toBeVisible();
});

test('creates and archives an article', async ({ page }, testInfo) => {
  await login(page);
  await selectSite(page, 'Primary Site');
  const articleTitle = `Playwright Launch Article ${Date.now()}-${testInfo.retry}`;
  const articleSlug = `playwright-launch-article-${Date.now()}-${testInfo.retry}`;

  await sidebarLink(page, 'Article').click();
  await page.getByRole('button', { name: /New Entry/i }).click();
  // A translatable type also carries the new entry's language in the URL.
  await expect(page).toHaveURL(/\/content\/article\/new(?:\?|$)/);

  // The editor's fields are schema-driven and mount asynchronously, so a single
  // fill() can race with React re-rendering the freshly mounted inputs (the
  // controlled value never registers). Retry fill + value assertion until both
  // controlled inputs reflect their values before saving.
  const slugInput = page.getByRole('textbox', { name: 'Slug' });
  const titleInput = page.getByRole('textbox', { name: 'Title' });
  await expect(async () => {
    await slugInput.fill(articleSlug);
    await titleInput.fill(articleTitle);
    await expect(slugInput).toHaveValue(articleSlug);
    await expect(titleInput).toHaveValue(articleTitle);
  }).toPass({ timeout: 10_000 });
  await Promise.all([
    waitForEntrySave(page, 'POST'),
    page.getByRole('button', { name: /Save Draft/i }).click({ force: true }),
  ]);

  await expect(page).toHaveURL(/\/content\/article\/.+/);
  await expect(
    page.getByRole('heading', { name: articleTitle }),
  ).toBeVisible();

  await Promise.all([
    waitForEntryArchive(page),
    page.getByRole('button', { name: /Archive Entry/i }).click(),
  ]);

  await expect(page).toHaveURL(/\/content\/article$/);
  // The editor can stay mounted briefly after the URL changes, and its header
  // and title textarea both match the title text. toHaveCount retries without
  // tripping strict mode until the list has replaced the editor.
  await expect(page.getByRole('textbox', { name: 'Title' })).toHaveCount(0);
  await expect(page.getByText(articleTitle, { exact: true })).toHaveCount(0);

  await sidebarLink(page, 'Archive').click();
  await expect(page.getByRole('heading', { name: 'Archive' })).toBeVisible();
  await expect(
    page.getByText(articleTitle, { exact: true }).first(),
  ).toBeVisible();
});

test('configures and removes a paused webhook', async ({ page }, testInfo) => {
  await login(page);
  await selectSite(page, 'Primary Site');
  const webhookName = `Playwright webhook ${Date.now()}-${testInfo.retry}`;

  await sidebarLink(page, 'Webhooks').click();
  await expect(page).toHaveURL(/\/webhooks$/);
  await page.getByRole('link', { name: 'Add webhook' }).click();
  await page.getByLabel('Name').fill(webhookName);
  await page.getByLabel('Description').fill('Created by the webhook E2E flow');
  await page
    .getByLabel('HTTPS URL')
    .fill('https://hooks.example.com/walnutcms-e2e');
  await page.getByRole('combobox', { name: 'Status' }).click();
  await page.getByRole('option', { name: 'Paused' }).click();
  await page
    .getByRole('checkbox', { name: /Entry published/i })
    .click();

  await page.getByRole('button', { name: 'Save webhook' }).click();
  await confirmReauthenticationIfShown(page);

  const secretDialog = page.getByRole('dialog', {
    name: 'Copy the signing secret',
  });
  await expect(secretDialog).toBeVisible();
  await secretDialog.getByRole('button').first().click();
  await secretDialog
    .getByRole('button', { name: 'I have copied the secret' })
    .click();
  await expect(page).toHaveURL(/\/webhooks\/[^/]+$/);

  await page.getByLabel('Content type keys').fill('article');
  await page.getByRole('button', { name: 'Minimal' }).click();
  await page.getByRole('button', { name: 'Save webhook' }).click();
  await confirmReauthenticationIfShown(page);
  await expect(page.getByText('Webhook saved')).toBeVisible();

  await page.getByRole('button', { name: 'Rotate signing secret' }).click();
  await confirmReauthenticationIfShown(page);
  await expect(secretDialog).toBeVisible();
  await secretDialog.getByRole('button').first().click();
  await secretDialog
    .getByRole('button', { name: 'I have copied the secret' })
    .click();

  await page.getByRole('tab', { name: 'Deliveries' }).click();
  await expect(page.getByText('No deliveries yet.')).toBeVisible();

  await page.getByRole('link', { name: 'Webhooks' }).first().click();
  const row = page.getByRole('row').filter({ hasText: webhookName });
  await expect(row).toBeVisible();
  await row.getByTitle('Delete').click();
  const deleteDialog = page.getByRole('alertdialog', {
    name: `Delete the webhook “${webhookName}”?`,
  });
  await deleteDialog.getByRole('button', { name: 'Delete' }).click();
  await expect(deleteDialog).not.toBeVisible();
  await expect(page.getByText(webhookName, { exact: true })).not.toBeVisible();
});

test('creates a form and shows a public submission in admin', async ({ page }, testInfo) => {
  await login(page);
  await selectSite(page, 'Primary Site');
  const slug = `playwright-contact-${Date.now()}-${testInfo.retry}`;
  const formName = `Playwright Contact ${Date.now()}-${testInfo.retry}`;

  await sidebarLink(page, 'Forms').click();
  await page.getByRole('link', { name: 'New form' }).click();
  await expect(page).toHaveURL(/\/forms\/new$/);

  await page.getByLabel('Name').fill(formName);
  await page.getByLabel('Slug').fill(slug);
  await page.getByRole('button', { name: 'Add field' }).click();
  await page.getByLabel('Question').fill('Name');
  const createFormResponsePromise = page.waitForResponse((response) => {
    const request = response.request();
    const pathname = new URL(request.url()).pathname;

    return (
      request.method() === 'POST' &&
      response.ok() &&
      /^\/api\/admin\/[^/]+\/forms$/.test(pathname)
    );
  });
  await page.getByRole('button', { name: 'Create form' }).click();
  const createFormResponse = await createFormResponsePromise;
  const createdForm = (await createFormResponse.json()) as {
    data: { id: string; slug: string; name: string };
  };

  await expect(page).toHaveURL(/\/forms$/);
  await expect(page.getByText(formName, { exact: true })).toBeVisible();

  const submission = await page.request.post(
    `${baseApiUrl}/api/v1/site-1/form/${createdForm.data.slug}`,
    {
      data: {
        name: 'Ada Lovelace',
      },
    },
  );
  expect(submission.status(), await submission.text()).toBe(201);

  await page.reload();
  await page.getByText(formName, { exact: true }).click();
  await expect(page.getByText(/Ada Lovelace/i)).toBeVisible();
});

test('updates settings and keeps the value after refresh', async ({ page }) => {
  await login(page);

  await sidebarLink(page, 'Settings').click();
  await expect(page).toHaveURL(/\/settings$/);

  // Unique per attempt so serial-mode retries still produce a dirty form.
  const updatedName = `WalnutCMS E2E ${Date.now()}`;
  const instanceName = page.getByLabel('Instance name');
  await instanceName.fill(updatedName);
  await page.getByRole('button', { name: 'Save', exact: true }).click();

  await expect(instanceName).toHaveValue(updatedName);
  await page.reload();
  await expect(page.getByLabel('Instance name')).toHaveValue(updatedName);
});

test('persists the selected color theme across reloads', async ({ page }) => {
  await login(page);

  const root = page.locator('html');
  const startedDark = await root.evaluate((element) =>
    element.classList.contains('dark'),
  );
  await page.getByRole('button', { name: 'Toggle theme' }).click();

  if (startedDark) {
    await expect(root).toHaveClass(/light/);
  } else {
    await expect(root).toHaveClass(/dark/);
  }

  const storedTheme = await page.evaluate(() =>
    window.localStorage.getItem('cms_theme'),
  );
  await page.reload();
  expect(await page.evaluate(() => window.localStorage.getItem('cms_theme'))).toBe(
    storedTheme,
  );
  await expect(root).toHaveClass(startedDark ? /light/ : /dark/);
});

test('keeps primary navigation usable on a mobile viewport', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/login');
  await page.getByLabel('Email').fill(superAdminEmail);
  await page.getByLabel('Password', { exact: true }).fill(superAdminPassword);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page).toHaveURL(/\/$/);

  await page.getByRole('button', { name: 'Open navigation' }).click();
  const navigation = page.getByRole('dialog', { name: 'Navigation' });
  await expect(navigation).toBeVisible();
  await navigation.getByRole('link', { name: 'Content Types' }).click();
  await expect(page).toHaveURL(/\/content-types$/);
  await expect(navigation).not.toBeVisible();
  await expect(
    page.getByRole('heading', { name: 'Content types' }),
  ).toBeVisible();
});

/**
 * Calls an admin endpoint with the dashboard's own API client, which signs
 * each request with the browser's device key. The password is confirmed first
 * because site and locale changes need a recent reauthentication.
 */
async function adminRequest(
  page: Page,
  method: 'POST' | 'PUT' | 'PATCH',
  path: string,
  data: unknown,
  { allow = [] as number[] } = {},
) {
  const call = (callMethod: string, endpoint: string, body: unknown) =>
    // A string, so the import runs in the page as Vite serves the module.
    page.evaluate<{ status: number; message: string }>(`
      import('/src/lib/api/client.ts').then(({ api }) =>
        api[${JSON.stringify(callMethod.toLowerCase())}](
          ${JSON.stringify(endpoint)},
          ${JSON.stringify(body)},
        ).then(
          () => ({ status: 200, message: '' }),
          (error) => ({ status: error.status ?? 0, message: error.message }),
        ),
      )
    `);

  const reauth = await call('POST', '/auth/reauthenticate', {
    password: superAdminPassword,
  });
  expect(reauth.status, reauth.message).toBe(200);
  const result = await call(method, path.replace(/^\/api/, ''), data);
  if (result.status !== 200 && !allow.includes(result.status)) {
    throw new Error(
      `${method} ${path} failed with ${result.status}: ${result.message}`,
    );
  }
}

test('translates an article and previews the draft on the frontend', async ({
  page,
  context,
}, testInfo) => {
  const previewURL = 'https://preview.example.com/api/preview';
  await login(page);
  await selectSite(page, 'Primary Site');

  // Preview needs a preview URL, a preview path, a public type and an active
  // API key; translating needs a second language and a translatable type.
  await adminRequest(
    page,
    'POST',
    '/api/admin/sites-management/site-1/locales',
    { code: 'fr', name: 'French' },
    { allow: [409] },
  );
  await adminRequest(page, 'PATCH', '/api/admin/site-1/content-types/article/settings', {
    is_localized: true,
    preview_path: '/blog/{slug}',
  });
  await adminRequest(page, 'PUT', '/api/admin/sites-management/site-1', {
    preview_url: previewURL,
  });
  await adminRequest(page, 'POST', '/api/admin/sites-management/site-1/api-keys', {
    name: `Playwright preview ${Date.now()}`,
  });
  // These requests bypass the dashboard's query cache, which still holds the
  // site as it was before them.
  await page.reload();

  const stamp = `${Date.now()}-${testInfo.retry}`;
  const articleTitle = `Playwright Translated Article ${stamp}`;
  await sidebarLink(page, 'Article').click();
  await page.getByRole('button', { name: /New Entry/i }).click();
  const titleInput = page.getByRole('textbox', { name: 'Title' });
  const slugInput = page.getByRole('textbox', { name: 'Slug' });
  await expect(async () => {
    await slugInput.fill(`playwright-translated-${stamp}`);
    await titleInput.fill(articleTitle);
    await expect(titleInput).toHaveValue(articleTitle);
  }).toPass({ timeout: 10_000 });
  await Promise.all([
    waitForEntrySave(page, 'POST'),
    page.getByRole('button', { name: /Save Draft/i }).click({ force: true }),
  ]);
  await expect(page).toHaveURL(/\/content\/article\/(?!new\b)[^/?]+$/);
  const englishURL = page.url();

  await page.getByRole('button', { name: /^Language: / }).click();
  await page.getByRole('menuitem', { name: /Add French/ }).focus();
  await page.keyboard.press('ArrowRight');
  await page.getByRole('menuitem', { name: /^Copy from / }).click();
  await expect(page).not.toHaveURL(englishURL);
  await expect(
    page.getByRole('button', { name: 'Language: French' }),
  ).toBeVisible();

  await page.getByRole('button', { name: 'Language: French' }).click();
  await page.getByRole('menuitem', { name: /English/ }).click();
  await expect(page).toHaveURL(englishURL);

  // The tab opens on the minted link; the frontend itself is stubbed.
  await context.route('https://preview.example.com/**', (route) =>
    route.fulfill({ status: 200, contentType: 'text/html', body: 'preview' }),
  );
  const [popup] = await Promise.all([
    page.waitForEvent('popup'),
    page.getByRole('button', { name: /^Preview/ }).click(),
  ]);
  await popup.waitForURL(/^https:\/\/preview\.example\.com\/api\/preview\?/);
  const minted = new URL(popup.url());
  expect(minted.searchParams.get('token')).toMatch(/^cmsp_[0-9a-f]+$/);
  await popup.close();
});
