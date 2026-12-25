import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { FormEditor } from './FormEditor';

function renderEditor() {
  return renderWithProviders(
    <MemoryRouter initialEntries={['/forms/new']}>
      <Routes>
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
