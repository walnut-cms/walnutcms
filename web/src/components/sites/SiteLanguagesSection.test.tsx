import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { toast } from 'sonner';
import { describe, expect, it } from 'vitest';
import type { LocaleUsage, Site, SiteLocale } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { SiteLanguagesSection } from './SiteLanguagesSection';

const BASE = '/api/admin/sites-management/site-1/locales';

const site = { id: 'site-1', name: 'Primary Site' } as Site;

function mockLocales(usage: Partial<LocaleUsage> = {}) {
  const locales: SiteLocale[] = [
    { code: 'en', name: 'English', is_default: true, position: 0 },
    {
      code: 'fr',
      name: 'French',
      is_default: false,
      fallback_code: null,
      position: 1,
    },
    {
      code: 'fr-CA',
      name: 'Canadian French',
      is_default: false,
      fallback_code: 'fr',
      position: 2,
    },
  ];
  const created: unknown[] = [];
  const deleted: string[] = [];
  server.use(
    http.get(BASE, () => HttpResponse.json({ data: locales })),
    http.post(BASE, async ({ request }) => {
      const body = (await request.json()) as SiteLocale;
      created.push(body);
      locales.push({ ...body, is_default: false });
      return HttpResponse.json({ data: body }, { status: 201 });
    }),
    http.get(`${BASE}/:code/usage`, () =>
      HttpResponse.json({
        data: { content_entries: 0, fallback_for: 0, ...usage },
      }),
    ),
    http.delete(`${BASE}/:code`, ({ params }) => {
      deleted.push(String(params.code));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return { created, deleted };
}

async function openDelete(user: ReturnType<typeof userEvent.setup>) {
  await user.click(
    await screen.findByRole('button', { name: 'Actions for French' }),
  );
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }));
}

describe('SiteLanguagesSection', () => {
  it('lists the languages with the default and each fallback', async () => {
    mockLocales();
    renderWithProviders(<SiteLanguagesSection site={site} />);

    // Rows are found by their code: names also appear as fallbacks.
    const row = (code: string) =>
      screen.getByText(code, { selector: 'code' }).closest('tr');
    await screen.findByText('fr-CA', { selector: 'code' });
    expect(row('en')).toHaveTextContent('Default');
    expect(row('fr')).toHaveTextContent('Default language');
    expect(row('fr-CA')).toHaveTextContent(/Canadian French.*French/);
  });

  it('adds a language, naming it from its code', async () => {
    const user = userEvent.setup();
    const { created } = mockLocales();
    renderWithProviders(<SiteLanguagesSection site={site} />);

    await user.click(
      await screen.findByRole('button', { name: 'Add language' }),
    );
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Code'), 'de');
    expect(within(dialog).getByLabelText('Name')).toHaveValue('German');
    await user.click(
      within(dialog).getByRole('button', { name: 'Add language' }),
    );

    await waitFor(() =>
      expect(created).toEqual([
        { code: 'de', name: 'German', fallback_code: null },
      ]),
    );
  });

  it('refuses a code the site already has', async () => {
    const user = userEvent.setup();
    mockLocales();
    renderWithProviders(<SiteLanguagesSection site={site} />);

    await user.click(
      await screen.findByRole('button', { name: 'Add language' }),
    );
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByLabelText('Code'), 'fr');

    expect(
      within(dialog).getByText('This site already has this language.'),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByRole('button', { name: 'Add language' }),
    ).toBeDisabled();
  });

  it('explains why a language in use cannot be deleted', async () => {
    const user = userEvent.setup();
    const { deleted } = mockLocales({ content_entries: 3, fallback_for: 1 });
    renderWithProviders(<SiteLanguagesSection site={site} />);

    await openDelete(user);

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith('French is still in use', {
        description:
          '3 content entries are written in it. 1 other language falls back to it.',
      }),
    );
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument();
    expect(deleted).toEqual([]);
  });

  it('confirms a delete with the translations it removes', async () => {
    const user = userEvent.setup();
    const { deleted } = mockLocales({
      term_translations: 2,
      asset_translations: 1,
    });
    renderWithProviders(<SiteLanguagesSection site={site} />);

    await openDelete(user);

    const confirmation = await screen.findByRole('alertdialog', {
      name: 'Delete the language French?',
    });
    expect(confirmation).toHaveTextContent(
      'Its translations are deleted with it: 2 terms, 1 asset and 0 forms.',
    );
    await user.click(
      within(confirmation).getByRole('button', { name: 'Delete' }),
    );

    await waitFor(() => expect(deleted).toEqual(['fr']));
  });
});
