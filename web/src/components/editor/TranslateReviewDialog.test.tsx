import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import type {
  AITranslateResponse,
  ContentField,
  EntryTranslation,
  SiteLocale,
} from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { TranslateReviewDialog } from './TranslateReviewDialog';

const locales: SiteLocale[] = [
  { code: 'en', name: 'English', is_default: true },
  { code: 'fr', name: 'French', is_default: false },
];

const fields: ContentField[] = [
  { key: 'title', label: 'Title', type: 'text' },
  { key: 'summary', label: 'Summary', type: 'textarea' },
];

const sources: EntryTranslation[] = [
  { entry_id: 'entry-en', locale: 'en', stage_key: 'published' },
];

function renderDialog() {
  const onApply = vi.fn();
  renderWithProviders(
    <TranslateReviewDialog
      open
      onOpenChange={vi.fn()}
      siteId="site-1"
      typeKey="article"
      fields={fields}
      locales={locales}
      targetLocale="fr"
      sources={sources}
      documentState={{ title: 'Ancien titre', summary: 'Ancien résumé' }}
      onApply={onApply}
    />,
    { initialSiteId: 'site-1' },
  );
  return { onApply };
}

/** Serves the source entry and answers each translation request in turn. */
function serveTranslations(...answers: (() => Response | Promise<Response>)[]) {
  const requests: { field_keys?: string[] }[] = [];
  server.use(
    http.get('/api/admin/site-1/content/article/entry-en', () =>
      HttpResponse.json({
        data: {
          entry: { id: 'entry-en', locale: 'en' },
          draft_version: {
            id: 'version-en',
            document: { title: 'Title', summary: 'Summary' },
          },
        },
      }),
    ),
    http.post('/api/admin/site-1/ai/translate', async ({ request }) => {
      requests.push((await request.json()) as { field_keys?: string[] });
      const answer = answers[requests.length - 1];
      return answer();
    }),
  );
  return requests;
}

function translated(
  values: Record<string, unknown>,
  failed: AITranslateResponse['failed_fields'] = [],
) {
  return () =>
    HttpResponse.json({
      data: {
        source_locale: 'en',
        target_locale: 'fr',
        fields: values,
        failed_fields: failed,
      },
    });
}

const BOTH = { title: 'Titre', summary: 'Résumé' };

describe('TranslateReviewDialog', () => {
  it('never applies fields of an earlier run when the next one fails', async () => {
    const user = userEvent.setup();
    serveTranslations(translated(BOTH), () =>
      HttpResponse.json(
        { error: { code: 'ai_failed', message: 'The AI is down' } },
        { status: 502 },
      ),
    );
    const { onApply } = renderDialog();

    await user.click(await screen.findByRole('button', { name: 'Translate' }));
    await screen.findByRole('button', { name: 'Apply 2 fields' });
    await user.click(screen.getByRole('button', { name: 'Translate again' }));

    expect(await screen.findByText('The AI is down')).toBeInTheDocument();
    const apply = screen.getByRole('button', { name: 'Apply 0 fields' });
    expect(apply).toBeDisabled();
    expect(onApply).not.toHaveBeenCalled();
  });

  it('applies only the fields that are still selected', async () => {
    const user = userEvent.setup();
    serveTranslations(translated(BOTH));
    const { onApply } = renderDialog();

    await user.click(await screen.findByRole('button', { name: 'Translate' }));
    await user.click(await screen.findByRole('checkbox', { name: 'Summary' }));
    await user.click(screen.getByRole('button', { name: 'Apply 1 field' }));

    expect(onApply).toHaveBeenCalledWith({ title: 'Titre' });
  });

  it('lists a field the AI failed on, and translates it again', async () => {
    const user = userEvent.setup();
    const requests = serveTranslations(
      translated({ title: 'Titre' }, [{ path: 'summary', reason: 'too_long' }]),
      translated({ summary: 'Résumé' }),
    );
    const { onApply } = renderDialog();

    await user.click(await screen.findByRole('button', { name: 'Translate' }));
    expect(
      await screen.findByText(/longer than the field allows/),
    ).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Summary' })).toBeDisabled();

    await user.click(screen.getByRole('button', { name: 'Retry' }));
    await user.click(
      await screen.findByRole('button', { name: 'Apply 2 fields' }),
    );

    expect(requests[1].field_keys).toEqual(['summary']);
    expect(onApply).toHaveBeenCalledWith(BOTH);
  });

  it('says when the source text does not load', async () => {
    const user = userEvent.setup();
    const requests = serveTranslations();
    server.use(
      http.get('/api/admin/site-1/content/article/entry-en', () =>
        HttpResponse.json(
          { error: { code: 'internal', message: 'No source' } },
          { status: 500 },
        ),
      ),
    );
    renderDialog();

    await user.click(await screen.findByRole('button', { name: 'Translate' }));

    await waitFor(() =>
      expect(screen.getByText('No source')).toBeInTheDocument(),
    );
    expect(requests).toHaveLength(0);
  });
});
