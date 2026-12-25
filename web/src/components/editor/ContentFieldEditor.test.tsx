import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { ContentFieldEditor } from './ContentFieldEditor';

describe('ContentFieldEditor media fields', () => {
  it('selects an asset beyond the first page', async () => {
    const offsets: number[] = [];
    server.use(
      http.get('/api/admin/site-1/assets', ({ request }) => {
        const offset = Number(new URL(request.url).searchParams.get('offset'));
        offsets.push(offset);
        const items =
          offset === 0
            ? Array.from({ length: 100 }, (_, index) => ({
                id: `asset-${index}`,
                filename: `recent-${index}.jpg`,
              }))
            : [{ id: 'older-asset', filename: 'older-document.pdf' }];
        return HttpResponse.json({
          data: items,
          meta: { total: 101, limit: 100, offset, hasMore: offset === 0 },
        });
      }),
    );
    const onFieldChange = vi.fn();
    const user = userEvent.setup();
    renderWithProviders(
      <ContentFieldEditor
        field={{ key: 'attachment', label: 'Attachment', type: 'media' }}
        value=""
        siteId="site-1"
        onFieldChange={onFieldChange}
      />,
    );

    await user.click(screen.getByRole('combobox', { name: 'Attachment' }));
    await user.click(
      await screen.findByRole('button', { name: 'Load more assets' }),
    );
    await user.click(
      await screen.findByRole('option', { name: 'older-document.pdf' }),
    );

    expect(offsets).toEqual([0, 100]);
    await waitFor(() =>
      expect(onFieldChange).toHaveBeenCalledWith('attachment', 'older-asset'),
    );
  });
});

describe('ContentFieldEditor number fields', () => {
  it('reports a cleared number as no value and exposes the bounds', async () => {
    const onFieldChange = vi.fn();
    const user = userEvent.setup();
    renderWithProviders(
      <ContentFieldEditor
        field={{
          key: 'rating',
          label: 'Rating',
          type: 'number',
          min: 1,
          max: 5,
        }}
        value={3}
        siteId="site-1"
        onFieldChange={onFieldChange}
      />,
    );

    const input = screen.getByRole('spinbutton', { name: 'Rating' });
    expect(input).toHaveAttribute('min', '1');
    expect(input).toHaveAttribute('max', '5');

    await user.clear(input);
    expect(onFieldChange).toHaveBeenLastCalledWith('rating', null);
  });
});

describe('ContentFieldEditor block lists', () => {
  it('prefills a new block with its field defaults and shows help text', async () => {
    const onFieldChange = vi.fn();
    const user = userEvent.setup();
    const field = {
      key: 'sections',
      label: 'Sections',
      type: 'block_list' as const,
      blocks: [
        {
          key: 'hero',
          label: 'Hero',
          fields: [
            { key: 'heading', label: 'Heading', type: 'text' as const },
            {
              key: 'align',
              label: 'Align',
              type: 'text' as const,
              default_value: 'left',
              help_text: 'Use left, center, or right.',
            },
          ],
        },
      ],
    };
    const { rerender } = renderWithProviders(
      <ContentFieldEditor
        field={field}
        value={[]}
        siteId="site-1"
        onFieldChange={onFieldChange}
      />,
    );

    await user.click(screen.getByRole('button', { name: 'Add block' }));

    expect(onFieldChange).toHaveBeenCalledTimes(1);
    const [, items] = onFieldChange.mock.calls[0];
    expect(items).toEqual([
      expect.objectContaining({ _blockType: 'hero', align: 'left' }),
    ]);

    rerender(
      <ContentFieldEditor
        field={field}
        value={items}
        siteId="site-1"
        onFieldChange={onFieldChange}
      />,
    );
    expect(screen.getByText('Use left, center, or right.')).toBeInTheDocument();
  });
});
