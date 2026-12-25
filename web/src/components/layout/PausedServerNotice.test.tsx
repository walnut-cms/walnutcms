import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { PausedServerNotice } from './PausedServerNotice';

function serveBackupConfig(paused: () => boolean) {
  server.use(
    http.get('/api/admin/backups/config', () =>
      HttpResponse.json({
        enabled: false,
        encryption_enabled: false,
        instance_paused: paused(),
        config_status: { is_configured: false, missing: [] },
      }),
    ),
  );
}

describe('PausedServerNotice', () => {
  it('activates a restored server only after confirmation', async () => {
    let paused = true;
    let activations = 0;
    serveBackupConfig(() => paused);
    server.use(
      http.post('/api/admin/backups/activate', () => {
        activations++;
        paused = false;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const user = userEvent.setup();
    renderWithProviders(<PausedServerNotice />);

    expect(
      await screen.findByText('This server is paused'),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Activate' }));
    expect(
      screen.getByText(/Make sure the old server is stopped/),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(activations).toBe(0);

    await user.click(screen.getByRole('button', { name: 'Activate' }));
    await user.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', {
        name: 'Activate',
      }),
    );
    await waitFor(() =>
      expect(
        screen.queryByText('This server is paused'),
      ).not.toBeInTheDocument(),
    );
    expect(activations).toBe(1);
  });

  it('stays hidden on an active server', async () => {
    let requests = 0;
    serveBackupConfig(() => {
      requests++;
      return false;
    });
    renderWithProviders(<PausedServerNotice />);
    await waitFor(() => expect(requests).toBe(1));
    expect(screen.queryByText('This server is paused')).not.toBeInTheDocument();
  });
});
