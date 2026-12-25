import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { ChangePassword } from './ChangePassword';

describe('ChangePassword page', () => {
  it('submits the password change and navigates back into the app', async () => {
    const user = userEvent.setup();

    server.use(
      http.get('/api/auth/me', () =>
        HttpResponse.json({
          id: 'user-2',
          email: 'temp@example.com',
          name: 'Temp User',
          role: 'author',
          is_verified: true,
          is_approved: true,
          is_active: true,
          must_change_password: true,
        }),
      ),
      http.post('/api/auth/change-password', () =>
        HttpResponse.json({ message: 'Password changed successfully' }),
      ),
    );

    renderWithProviders(
      <MemoryRouter initialEntries={['/change-password']}>
        <Routes>
          <Route path="/change-password" element={<ChangePassword />} />
          <Route path="/" element={<div>Dashboard Home</div>} />
        </Routes>
      </MemoryRouter>,
      { withRouter: false },
    );

    await waitFor(() =>
      expect(screen.getByText('Change your password')).toBeInTheDocument(),
    );

    await user.click(
      screen.getByRole('button', { name: /Show current password/i }),
    );
    expect(
      screen.getByLabelText(/Current Password/i, { selector: 'input' }),
    ).toHaveAttribute('type', 'text');
    await user.click(
      screen.getByRole('button', { name: /Show new password/i }),
    );
    expect(
      screen.getByLabelText(/^New Password$/i, { selector: 'input' }),
    ).toHaveAttribute('type', 'text');
    await user.click(
      screen.getByRole('button', { name: /Show confirm new password/i }),
    );
    expect(
      screen.getByLabelText(/Confirm New Password/i, { selector: 'input' }),
    ).toHaveAttribute('type', 'text');

    await user.type(
      screen.getByLabelText(/Current Password/i, { selector: 'input' }),
      'correct-horse-battery',
    );
    await user.type(
      screen.getByLabelText(/^New Password$/i, { selector: 'input' }),
      'correct-horse-battery-new',
    );
    await user.type(
      screen.getByLabelText(/Confirm New Password/i, { selector: 'input' }),
      'correct-horse-battery-new',
    );
    await user.click(screen.getByRole('button', { name: /Update Password/i }));

    await waitFor(() =>
      expect(screen.getByText('Dashboard Home')).toBeInTheDocument(),
    );
  });
});
