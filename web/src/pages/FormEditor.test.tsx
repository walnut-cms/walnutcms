import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { toast } from 'sonner';
import { describe, expect, it } from 'vitest';
import { emptyFormEmail } from '@/components/forms/formEmail';
import type { FormEmail, FormSchema } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { FormEditor } from './FormEditor';

function renderEditor(path = '/forms/new') {
  return renderWithProviders(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/forms/:formId/edit" element={<FormEditor />} />
        <Route path="/forms/new" element={<FormEditor />} />
        <Route path="/forms" element={<div>Forms Landing</div>} />
      </Routes>
    </MemoryRouter>,
    { withRouter: false, initialSiteId: 'site-1' },
  );
}

describe('FormEditor page', () => {
  it('shows a site selection prompt when no site is selected', () => {
    renderWithProviders(<FormEditor />);
    expect(
      screen.getByText(/Select a site to create forms/i),
    ).toBeInTheDocument();
  });

  it('blocks saving a form without fields', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.type(screen.getByLabelText('Name'), 'Newsletter');
    await user.click(screen.getByRole('button', { name: 'Create form' }));

    // Stays on the editor instead of navigating away.
    expect(screen.queryByText('Forms Landing')).not.toBeInTheDocument();
    expect(screen.getByLabelText('Name')).toBeInTheDocument();
  });

  it('auto-generates the field key from the question label', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.click(screen.getByRole('button', { name: /Add field/i }));
    await user.type(screen.getByLabelText('Question'), 'Email Address!');

    expect(screen.getByLabelText('Key')).toHaveValue('email_address');
  });

  it('keeps generated duplicate keys within the server limit', async () => {
    const user = userEvent.setup();
    renderEditor();
    const longLabel = 'a'.repeat(64);

    await user.click(screen.getByRole('button', { name: /Add field/i }));
    await user.type(screen.getByLabelText('Question'), longLabel);
    await user.click(screen.getByRole('button', { name: /Add field/i }));
    await user.type(screen.getAllByLabelText('Question')[1], longLabel);

    const keys = screen.getAllByLabelText('Key');
    expect(keys[0]).toHaveValue(longLabel);
    expect(keys[1]).toHaveValue(`${'a'.repeat(62)}_2`);
  });

  it('creates a form with fields when a site is selected', async () => {
    const user = userEvent.setup();
    let requestBody: Record<string, unknown> | undefined;
    server.use(
      http.post('/api/admin/site-1/forms', async ({ request }) => {
        requestBody = (await request.json()) as Record<string, unknown>;
        return HttpResponse.json({
          data: {
            id: 'form-new',
            site_id: 'site-1',
            name: 'Newsletter',
            slug: 'newsletter',
            is_active: true,
            schema: requestBody.schema,
          },
        });
      }),
    );
    renderEditor();

    await user.type(screen.getByLabelText('Name'), 'Newsletter');
    await user.type(screen.getByLabelText('Slug'), 'newsletter');

    await user.click(screen.getByRole('button', { name: /Add field/i }));
    await user.type(screen.getByLabelText('Question'), 'Email');

    await user.click(screen.getByRole('button', { name: 'Create form' }));

    await waitFor(() =>
      expect(screen.getByText('Forms Landing')).toBeInTheDocument(),
    );
    expect(requestBody).toMatchObject({
      schema: {
        fields: [
          {
            key: 'email',
            label: 'Email',
            type: 'text',
          },
        ],
      },
    });
  });
  it('previews the endpoint from the name and keeps a typed slug URL-safe', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.type(screen.getByLabelText('Name'), 'Contact Us!');
    expect(screen.getByTitle(/\/form\/contact-us$/)).toBeInTheDocument();

    await user.type(screen.getByLabelText('Slug'), 'My Form_2');
    expect(screen.getByLabelText('Slug')).toHaveValue('my-form-2');
    expect(screen.getByTitle(/\/form\/my-form-2$/)).toBeInTheDocument();
  });

  it('marks the inputs that block saving', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.click(screen.getByRole('button', { name: /Add field/i }));
    await user.click(screen.getByRole('button', { name: 'Create form' }));

    expect(screen.getByLabelText('Name')).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    expect(screen.getByText('Enter a name.')).toBeInTheDocument();
    expect(screen.getByLabelText('Question')).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    expect(screen.getByText('Enter a question.')).toBeInTheDocument();
    expect(screen.queryByText('Forms Landing')).not.toBeInTheDocument();
  });
  it('collapses details and fields to a summary, and reopens them on errors', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.type(screen.getByLabelText('Name'), 'Contact');
    await user.click(screen.getByRole('button', { name: /^Details/ }));
    expect(screen.queryByLabelText('Name')).not.toBeInTheDocument();
    expect(
      screen.getByText('Contact · /form/contact · Accepting submissions'),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Add field/i }));
    const question = screen.getByLabelText('Question');
    expect(question).toHaveFocus();
    await user.type(question, 'Email');
    const toggle = screen.getByRole('button', { name: /Email.*Short answer/ });
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await user.click(toggle);
    expect(screen.queryByLabelText('Question')).not.toBeInTheDocument();

    // A collapsed field with a problem opens again when saving fails.
    await user.click(toggle);
    await user.clear(screen.getByLabelText('Key'));
    await user.click(toggle);
    await user.click(screen.getByRole('button', { name: 'Create form' }));
    expect(screen.getByLabelText('Key')).toHaveAttribute(
      'aria-invalid',
      'true',
    );
  });
});

const contactFields = [
  { key: 'name', label: 'Name', type: 'text' },
  { key: 'email', label: 'Email', type: 'email' },
];

/** Serves a saved form and records what the editor saves. */
function mockForm(email: FormEmail, fields: object[] = contactFields) {
  const saved: { email: FormEmail; schema: FormSchema }[] = [];
  const record = {
    id: 'form-1',
    site_id: 'site-1',
    name: 'Contact',
    slug: 'contact',
    is_active: true,
    schema: { fields },
    email,
  };
  server.use(
    http.get('/api/admin/site-1/forms/form-1', () =>
      HttpResponse.json({ data: record }),
    ),
    http.put('/api/admin/site-1/forms/form-1', async ({ request }) => {
      saved.push((await request.json()) as (typeof saved)[number]);
      return HttpResponse.json({ data: record });
    }),
  );
  return saved;
}

const replyBody = {
  type: 'doc',
  content: [
    { type: 'paragraph', content: [{ type: 'text', text: 'Hi {name}' }] },
  ],
};

describe('FormEditor emails', () => {
  it('notifies a role, a person and an outside address', async () => {
    const user = userEvent.setup();
    const saved = mockForm(emptyFormEmail());
    renderEditor('/forms/form-1/edit');

    await user.click(await screen.findByLabelText('Notify your team'));
    await user.click(await screen.findByRole('button', { name: 'Add to To' }));
    await user.click(await screen.findByRole('option', { name: 'Editor' }));
    // The list stays open for more, without what was already picked.
    expect(
      screen.queryByRole('option', { name: 'Editor' }),
    ).not.toBeInTheDocument();
    await user.type(
      screen.getByPlaceholderText('Search people, or type an email address'),
      'Sales@Partner.com',
    );
    await user.click(
      screen.getByRole('option', { name: 'Add sales@partner.com' }),
    );
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Add to CC' }));
    await user.click(await screen.findByRole('option', { name: /^Admin/ }));
    await user.keyboard('{Escape}');

    expect(
      screen.getByText(/^4 people will get this now\./),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Save changes' }));

    await waitFor(() => expect(saved).toHaveLength(1));
    expect(saved[0].email.notify).toEqual({
      enabled: true,
      subject: '',
      include_answers: true,
      to: [
        { type: 'role', value: 'editor' },
        { type: 'address', value: 'sales@partner.com' },
      ],
      cc: [{ type: 'user', value: 'user-1' }],
      bcc: [],
    });
  });

  it('shows beside its input what stops an email from being saved', async () => {
    const user = userEvent.setup();
    const saved = mockForm(emptyFormEmail());
    renderEditor('/forms/form-1/edit');

    await user.click(await screen.findByLabelText('Notify your team'));
    await user.click(screen.getByLabelText('Reply to the visitor'));
    expect(
      screen.queryByText('Add at least one recipient in To.'),
    ).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Save changes' }));

    expect(
      screen.getByText('Add at least one recipient in To.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Enter a subject.')).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Message' })).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    expect(saved).toHaveLength(0);
  });

  it("replies to the address in the form's email field", async () => {
    const user = userEvent.setup();
    const email = emptyFormEmail();
    email.reply.body = replyBody;
    const saved = mockForm(email);
    renderEditor('/forms/form-1/edit');

    await user.click(await screen.findByLabelText('Reply to the visitor'));
    expect(
      screen.getByRole('combobox', { name: 'Send to the address in' }),
    ).toHaveTextContent('Email');
    await user.type(screen.getByLabelText('Subject'), 'Thanks');
    await user.click(screen.getByRole('button', { name: 'Save changes' }));

    await waitFor(() => expect(saved).toHaveLength(1));
    expect(saved[0].email.reply).toEqual({
      enabled: true,
      field: 'email',
      reply_to: '',
      subject: 'Thanks',
      body: replyBody,
    });
  });

  it('cannot reply without an email field', async () => {
    mockForm(emptyFormEmail(), [contactFields[0]]);
    renderEditor('/forms/form-1/edit');

    expect(await screen.findByLabelText('Reply to the visitor')).toBeDisabled();
    expect(
      screen.getByText(/^Add an email field to this form first/),
    ).toBeInTheDocument();
  });

  it('keeps the key of a new field that an email already uses', async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.click(screen.getByRole('button', { name: /Add field/i }));
    await user.type(screen.getByLabelText('Question'), 'Topic');
    await user.click(screen.getByLabelText('Notify your team'));
    await user.type(screen.getByLabelText('Subject'), 'New {{topic}');
    await user.type(screen.getByLabelText('Question'), ' of interest');

    expect(screen.getByLabelText('Key')).toHaveValue('topic');
  });

  it('previews the reply as it is on screen', async () => {
    const user = userEvent.setup();
    const email = emptyFormEmail();
    email.reply = {
      ...email.reply,
      enabled: true,
      field: 'email',
      subject: 'Hi {name}',
      body: replyBody,
    };
    mockForm(email);
    let draft: unknown;
    server.use(
      http.post(
        '/api/admin/site-1/forms/email/preview',
        async ({ request }) => {
          draft = await request.json();
          return HttpResponse.json({ subject: 'Hi Admin', html: '<p>Hi</p>' });
        },
      ),
    );
    renderEditor('/forms/form-1/edit');

    await user.click(await screen.findByRole('button', { name: 'Preview' }));
    const dialog = await screen.findByRole('dialog', { name: 'Hi Admin' });
    const frame = within(dialog).getByTitle('Email preview');
    expect(frame).toHaveAttribute('srcdoc', '<p>Hi</p>');
    expect(frame).toHaveAttribute('sandbox', '');
    expect(draft).toMatchObject({ kind: 'reply', name: 'Contact', email });
  });

  it("sends a test and shows the provider's reason when it fails", async () => {
    const user = userEvent.setup();
    const email = emptyFormEmail();
    email.notify.enabled = true;
    email.notify.to = [{ type: 'role', value: 'editor' }];
    mockForm(email);
    server.use(
      http.post('/api/admin/site-1/forms/email/test', () =>
        HttpResponse.json(
          {
            error: {
              code: 'email_not_sent',
              message: 'Domain is not verified',
            },
          },
          { status: 422 },
        ),
      ),
    );
    renderEditor('/forms/form-1/edit');

    const button = await screen.findByRole('button', {
      name: 'Send me a test',
    });
    await waitFor(() => expect(button).toBeEnabled());
    await user.click(button);
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith('Domain is not verified'),
    );
  });

  it('says so when email is off', async () => {
    mockForm(emptyFormEmail());
    server.use(
      http.get('/api/admin/site-1/forms/email/options', () =>
        HttpResponse.json({
          sender: { available: false, own: false, from_email: '' },
          roles: [],
          people: [],
        }),
      ),
    );
    renderEditor('/forms/form-1/edit');

    expect(
      await screen.findByText(
        /^Email is turned off, so this form sends nothing\./,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Set up email' })).toHaveAttribute(
      'href',
      '/plugins',
    );
  });
});
