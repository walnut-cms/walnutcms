import { fireEvent, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { MemoryRouter, Route, Routes } from 'react-router';
import { describe, expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { NewSite } from './NewSite';

describe('NewSite page', () => {
  it.each(['r2', 's3'] as const)(
    'creates a site with %s storage settings',
    async (provider) => {
      const user = userEvent.setup();
      let requestBody: Record<string, unknown> | null = null;

      server.use(
        http.post('/api/admin/sites-management', async ({ request }) => {
          requestBody = (await request.json()) as Record<string, unknown>;
          return HttpResponse.json({
            data: {
              id: 'mysite',
            },
          });
        }),
      );

      renderWithProviders(
        <MemoryRouter initialEntries={['/sites/new']}>
          <Routes>
            <Route path="/sites/new" element={<NewSite />} />
            <Route path="/" element={<div>Sites Home</div>} />
          </Routes>
        </MemoryRouter>,
        { withRouter: false },
      );

      if (provider === 's3') {
        await user.click(
          screen.getByRole('combobox', { name: 'Storage provider' }),
        );
        await user.click(screen.getByRole('option', { name: 'AWS S3' }));
      }
      const siteIdInput = screen.getByLabelText(/Site ID/i);
      fireEvent.change(siteIdInput, { target: { value: 'My Site!' } });
      expect(screen.getByDisplayValue('mysite')).toBeInTheDocument();

      fireEvent.change(screen.getByLabelText(/Site name/i), {
        target: { value: 'My Site' },
      });
      fireEvent.change(screen.getByLabelText(/^Domain/i), {
        target: { value: 'example.com' },
      });
      fireEvent.change(screen.getByLabelText(/^Description/i), {
        target: { value: 'Migration target site' },
      });
      fireEvent.change(screen.getByLabelText(/Bucket name/i), {
        target: { value: 'cms-bucket' },
      });
      fireEvent.change(screen.getByLabelText(/Access key/i), {
        target: { value: 'access-key' },
      });
      fireEvent.change(screen.getByLabelText(/Secret key/i), {
        target: { value: 'secret-key' },
      });
      if (provider === 'r2') {
        fireEvent.change(screen.getByLabelText(/Endpoint/i), {
          target: { value: 'https://account-id.r2.cloudflarestorage.com' },
        });
        fireEvent.change(screen.getByLabelText(/Public URL/i), {
          target: { value: 'https://cdn.example.com' },
        });
      } else {
        await user.click(
          screen.getByRole('checkbox', { name: /Private bucket/i }),
        );
        fireEvent.change(screen.getByLabelText(/CloudFront URL/i), {
          target: { value: 'https://assets.cloudfront.net' },
        });
      }
      await user.click(screen.getByRole('button', { name: /Create site/i }));

      await waitFor(() =>
        expect(screen.getByText('Sites Home')).toBeInTheDocument(),
      );
      expect(requestBody).toMatchObject({
        id: 'mysite',
        name: 'My Site',
        domain: 'example.com',
        description: 'Migration target site',
        storage_provider: provider,
        [`${provider}_bucket`]: 'cms-bucket',
        [`${provider}_access_key`]: 'access-key',
        [`${provider}_secret_key`]: 'secret-key',
        ...(provider === 'r2'
          ? {
              r2_endpoint: 'https://account-id.r2.cloudflarestorage.com',
              r2_public_url: 'https://cdn.example.com',
            }
          : {
              s3_region: 'us-east-1',
              s3_is_private: true,
              cloudfront_url: 'https://assets.cloudfront.net',
            }),
      });
    },
  );

  it('creates a site with local storage and no bucket settings', async () => {
    const user = userEvent.setup();
    let requestBody: Record<string, unknown> | null = null;
    server.use(
      http.post('/api/admin/sites-management', async ({ request }) => {
        requestBody = (await request.json()) as Record<string, unknown>;
        return HttpResponse.json({ data: { id: 'mysite' } });
      }),
    );

    renderWithProviders(
      <MemoryRouter initialEntries={['/sites/new']}>
        <Routes>
          <Route path="/sites/new" element={<NewSite />} />
          <Route path="/" element={<div>Sites Home</div>} />
        </Routes>
      </MemoryRouter>,
      { withRouter: false },
    );

    await user.click(
      screen.getByRole('combobox', { name: 'Storage provider' }),
    );
    await user.click(screen.getByRole('option', { name: 'Local filesystem' }));

    expect(screen.queryByLabelText(/Bucket name/i)).not.toBeInTheDocument();
    expect(screen.getByText(/LOCAL_STORAGE_DIR/)).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText(/Site ID/i), {
      target: { value: 'mysite' },
    });
    fireEvent.change(screen.getByLabelText(/Site name/i), {
      target: { value: 'My Site' },
    });
    await user.click(screen.getByRole('button', { name: /Create site/i }));

    await waitFor(() =>
      expect(screen.getByText('Sites Home')).toBeInTheDocument(),
    );
    expect(requestBody).toMatchObject({
      id: 'mysite',
      name: 'My Site',
      storage_provider: 'local',
    });
  });
});
