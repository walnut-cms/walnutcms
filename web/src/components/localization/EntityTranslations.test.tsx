import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { emptyFormEmail } from '@/components/forms/formEmail';
import type { Form } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { FormTranslations } from './EntityTranslations';

const text = (value: string, bold = false) => ({
  type: 'text',
  text: value,
  ...(bold && { marks: [{ type: 'bold' }] }),
});
const message = (...content: object[]) => ({
  type: 'doc',
  content: [{ type: 'paragraph', content }],
});

const email = emptyFormEmail();
email.reply = {
  ...email.reply,
  enabled: true,
  field: 'email',
  subject: 'Thanks {name}',
  body: message(text('Hello '), text('{name}', true)),
};
const form = {
  id: 'form-1',
  site_id: 'site-1',
  name: 'Contact',
  slug: 'contact',
  is_active: true,
  schema: { fields: [{ key: 'name', label: 'Name', type: 'text' }] },
  email,
} as Form;

function mockTranslations(content?: object) {
  const saved: unknown[] = [];
  server.use(
    http.get('/api/admin/site-1/locales', () =>
      HttpResponse.json([
        { code: 'en', name: 'English', is_default: true },
        { code: 'fr', name: 'French', is_default: false },
      ]),
    ),
    http.get('/api/admin/site-1/forms/form-1/translations', () =>
      HttpResponse.json(
        content ? [{ form_id: 'form-1', locale: 'fr', content }] : [],
      ),
    ),
    http.put(
      '/api/admin/site-1/forms/form-1/translations/fr',
      async ({ request }) => {
        saved.push(await request.json());
        return HttpResponse.json({
          form_id: 'form-1',
          locale: 'fr',
          content: {},
        });
      },
    ),
  );
  renderWithProviders(<FormTranslations siteId="site-1" form={form} />, {
    initialSiteId: 'site-1',
  });
  return saved;
}

describe('FormTranslations automatic reply', () => {
  it('translates the message piece by piece and keeps its formatting', async () => {
    const user = userEvent.setup();
    let sent: { strings: Record<string, string> } | undefined;
    server.use(
      http.post(
        '/api/admin/site-1/ai/translate-strings',
        async ({ request }) => {
          sent = (await request.json()) as typeof sent;
          return HttpResponse.json({
            strings: {
              'name.label': 'Nom',
              'reply.subject': 'Merci {name}',
              'reply.body.0': 'Bonjour',
              'reply.body.1': '{name}',
            },
            failed: ['name.placeholder'],
          });
        },
      ),
    );
    const saved = mockTranslations();

    await user.click(
      await screen.findByRole('button', { name: 'Add a French translation' }),
    );
    await user.click(
      await screen.findByRole('button', { name: 'Translate with AI' }),
    );
    await waitFor(() =>
      expect(
        screen.getByRole('textbox', { name: 'Message' }),
      ).toHaveTextContent('Bonjour {name}'),
    );
    expect(sent?.strings).toEqual({
      'name.label': 'Name',
      'reply.subject': 'Thanks {name}',
      'reply.body.0': 'Hello',
      'reply.body.1': '{name}',
    });

    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(saved).toEqual([
        {
          fields: { name: { label: 'Nom' } },
          reply: {
            subject: 'Merci {name}',
            body: message(text('Bonjour '), text('{name}', true)),
          },
        },
      ]),
    );
  });

  it('leaves the message as it is when one of its pieces failed', async () => {
    const user = userEvent.setup();
    server.use(
      http.post('/api/admin/site-1/ai/translate-strings', () =>
        HttpResponse.json({
          strings: { 'name.label': 'Nom', 'reply.body.0': 'Bonjour' },
          failed: ['reply.subject', 'reply.body.1'],
        }),
      ),
    );
    const body = message(text('Salut'));
    mockTranslations({ fields: {}, reply: { subject: 'Merci', body } });

    await user.click(
      await screen.findByRole('button', {
        name: 'Edit the French translation',
      }),
    );
    await user.click(
      await screen.findByRole('button', { name: 'Translate with AI' }),
    );

    await waitFor(() =>
      expect(screen.getByLabelText('Label')).toHaveValue('Nom'),
    );
    const editor = screen.getByRole('textbox', { name: 'Message' });
    expect(editor).toHaveTextContent('Salut');
    expect(editor).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByLabelText('Subject')).toHaveValue('Merci');
  });
});
