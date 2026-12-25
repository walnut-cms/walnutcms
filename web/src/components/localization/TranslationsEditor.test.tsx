import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { toast } from 'sonner';
import { describe, expect, it, vi } from 'vitest';
import type { SiteLocale } from '@/lib/api';
import { server } from '@/test/server';
import {
  type TranslatableText,
  TranslationsEditor,
} from './TranslationsEditor';

const locales: SiteLocale[] = [
  { code: 'en', name: 'English', is_default: true },
  { code: 'fr', name: 'French', is_default: false },
  { code: 'de', name: 'German', is_default: false },
];

const texts: TranslatableText[] = [
  { key: 'alt_text', label: 'Alt text' },
  { key: 'caption', label: 'Caption', multiline: true },
];

const base = { alt_text: 'A walnut on a table', caption: '' };

function renderEditor(
  props: Partial<Parameters<typeof TranslationsEditor>[0]> = {},
) {
  const onSave = vi.fn(() => Promise.resolve());
  const onRemove = vi.fn(() => Promise.resolve());
  render(
    <TranslationsEditor
      siteId="site-1"
      locales={locales}
      texts={texts}
      base={base}
      translations={[
        { locale: 'fr', values: { alt_text: 'Une noix sur une table' } },
      ]}
      aiAvailable
      onSave={onSave}
      onRemove={onRemove}
      {...props}
    />,
  );
  return { onSave, onRemove };
}

describe('TranslationsEditor', () => {
  it('lists each language with whether it has its own text', () => {
    renderEditor();

    expect(screen.getAllByText('Translated')).toHaveLength(1);
    expect(screen.getAllByText('Uses the default text')).toHaveLength(2);
  });

  it('edits a translation with the default text as each placeholder', async () => {
    const user = userEvent.setup();
    const { onSave } = renderEditor();

    await user.click(
      screen.getByRole('button', { name: 'Edit the French translation' }),
    );
    const alt = screen.getByLabelText('Alt text');
    expect(alt).toHaveValue('Une noix sur une table');
    expect(alt).toHaveAttribute('placeholder', 'A walnut on a table');

    await user.type(screen.getByLabelText('Caption'), 'Une légende');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(onSave).toHaveBeenCalledWith('fr', {
      alt_text: 'Une noix sur une table',
      caption: 'Une légende',
    });
    await waitFor(() =>
      expect(screen.queryByLabelText('Alt text')).not.toBeInTheDocument(),
    );
  });

  it('fills texts from the AI for review and marks the ones it missed', async () => {
    const user = userEvent.setup();
    let sent: unknown;
    server.use(
      http.post(
        '/api/admin/site-1/ai/translate-strings',
        async ({ request }) => {
          sent = await request.json();
          return HttpResponse.json({
            strings: { alt_text: 'Eine Walnuss auf einem Tisch' },
            failed: ['caption'],
          });
        },
      ),
    );
    const { onSave } = renderEditor({ base: { ...base, caption: 'Hello' } });

    await user.click(
      screen.getByRole('button', { name: 'Add a German translation' }),
    );
    await user.click(screen.getByRole('button', { name: 'Translate with AI' }));

    await waitFor(() =>
      expect(screen.getByLabelText('Alt text')).toHaveValue(
        'Eine Walnuss auf einem Tisch',
      ),
    );
    expect(sent).toEqual({
      source_locale: 'en',
      target_locale: 'de',
      strings: { alt_text: 'A walnut on a table', caption: 'Hello' },
    });
    expect(screen.getByLabelText('Caption')).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    expect(toast.warning).toHaveBeenCalledWith(
      '1 text could not be translated.',
    );
    // Nothing is saved until the person reviews it.
    expect(onSave).not.toHaveBeenCalled();
  });

  it('keeps text typed while the AI is translating', async () => {
    const user = userEvent.setup();
    let answer = () => {};
    const answered = new Promise<void>((resolve) => {
      answer = resolve;
    });
    server.use(
      http.post('/api/admin/site-1/ai/translate-strings', async () => {
        await answered;
        return HttpResponse.json({
          strings: { alt_text: 'Eine Walnuss', caption: 'Hallo' },
          failed: [],
        });
      }),
    );
    renderEditor({ base: { ...base, caption: 'Hello' } });

    await user.click(
      screen.getByRole('button', { name: 'Add a German translation' }),
    );
    await user.type(screen.getByLabelText('Alt text'), 'Alt');
    await user.click(screen.getByRole('button', { name: 'Translate with AI' }));
    await user.type(screen.getByLabelText('Caption'), 'Guten Tag');
    answer();

    // Text typed before the request is still replaced.
    await waitFor(() =>
      expect(screen.getByLabelText('Alt text')).toHaveValue('Eine Walnuss'),
    );
    expect(screen.getByLabelText('Caption')).toHaveValue('Guten Tag');
  });

  it('keeps unsaved text while another language is opened', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.click(
      screen.getByRole('button', { name: 'Edit the French translation' }),
    );
    await user.type(screen.getByLabelText('Caption'), 'Une légende');
    await user.click(
      screen.getByRole('button', { name: 'Add a German translation' }),
    );

    expect(screen.getByDisplayValue('Une légende')).toBeInTheDocument();
    expect(screen.getAllByLabelText('Alt text')).toHaveLength(2);
  });

  it('removes a translation whose texts are all cleared', async () => {
    const user = userEvent.setup();
    const { onSave, onRemove } = renderEditor();

    await user.click(
      screen.getByRole('button', { name: 'Edit the French translation' }),
    );
    await user.clear(screen.getByLabelText('Alt text'));
    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(onRemove).toHaveBeenCalledWith('fr');
    expect(onSave).not.toHaveBeenCalled();
  });

  it('asks for a required text before saving the others', async () => {
    const user = userEvent.setup();
    const { onSave } = renderEditor({
      texts: [{ ...texts[0], required: true }, texts[1]],
    });

    await user.click(
      screen.getByRole('button', { name: 'Add a German translation' }),
    );
    await user.type(screen.getByLabelText('Caption'), 'Eine Walnuss');
    await user.click(screen.getByRole('button', { name: 'Save' }));

    expect(screen.getByText('Alt text is required.')).toBeInTheDocument();
    expect(onSave).not.toHaveBeenCalled();
  });

  it('removes a translation', async () => {
    const user = userEvent.setup();
    const { onRemove } = renderEditor();

    await user.click(
      screen.getByRole('button', { name: 'Remove the French translation' }),
    );

    expect(onRemove).toHaveBeenCalledWith('fr');
  });

  it('only lists translations without permission to change them', () => {
    renderEditor({ readOnly: true });

    expect(
      screen.queryByRole('button', { name: /translation/ }),
    ).not.toBeInTheDocument();
  });
});
