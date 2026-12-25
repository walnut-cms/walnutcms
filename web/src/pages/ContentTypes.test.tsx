import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { ContentTypes } from './ContentTypes';

function renderList() {
  return renderWithProviders(
    <MemoryRouter initialEntries={['/content-types']}>
      <Routes>
        <Route path="/content-types" element={<ContentTypes />} />
        <Route path="/content-types/new" element={<div>New type page</div>} />
        <Route
          path="/content-types/:typeKey"
          element={<div>Type editor page</div>}
        />
      </Routes>
    </MemoryRouter>,
    { withRouter: false, initialSiteId: 'site-1' },
  );
}

describe('ContentTypes page', () => {
  it('lists content types with their shape and settings', async () => {
    renderList();

    const row = (await screen.findByRole('link', { name: 'Article' })).closest(
      'tr',
    ) as HTMLElement;
    expect(within(row).getByText('article')).toBeInTheDocument();
    expect(within(row).getByText('Built-in')).toBeInTheDocument();
    expect(within(row).getByText('5')).toBeInTheDocument();
    expect(within(row).getByText('Public')).toBeInTheDocument();
  });

  it('opens a type from its row and new types on their own page', async () => {
    const user = userEvent.setup();
    renderList();

    await user.click(await screen.findByRole('link', { name: 'Article' }));
    expect(screen.getByText('Type editor page')).toBeInTheDocument();
  });

  it('starts a new content type on its own page', async () => {
    const user = userEvent.setup();
    renderList();

    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'Article' })).toBeInTheDocument(),
    );
    await user.click(screen.getByRole('link', { name: /New content type/i }));
    expect(screen.getByText('New type page')).toBeInTheDocument();
  });
});
