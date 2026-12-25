import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { Forms } from './Forms';

describe('Forms page', () => {
  it('lists forms and opens a form’s responses page', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <MemoryRouter initialEntries={['/forms']}>
        <Routes>
          <Route path="/forms" element={<Forms />} />
          <Route path="/forms/:formId" element={<div>Responses page</div>} />
        </Routes>
      </MemoryRouter>,
      { withRouter: false, initialSiteId: 'site-1' },
    );

    const link = await screen.findByRole('link', { name: 'Contact' });
    expect(link).toHaveAttribute('href', '/forms/form-1');
    expect(screen.getByText('/form/contact')).toBeInTheDocument();

    await user.click(link);
    await waitFor(() =>
      expect(screen.getByText('Responses page')).toBeInTheDocument(),
    );
  });
});
