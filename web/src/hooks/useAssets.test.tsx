import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { expect, it } from 'vitest';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { invalidateAssetQueries, useInfiniteAssets } from './useAssets';

function AssetNames() {
  const { data, fetchNextPage } = useInfiniteAssets(
    { siteId: 'site-1' },
    { pageSize: 2 },
  );
  return (
    <>
      <button type="button" onClick={() => void fetchNextPage()}>
        More
      </button>
      <p data-testid="names">
        {data?.pages
          .map((page) => page.items.map((asset) => asset.id).join(' '))
          .join(' | ')}
      </p>
    </>
  );
}

it('refetches every loaded page with one request', async () => {
  let assets = ['a', 'b', 'c', 'd', 'e', 'f', 'g'];
  const requests: string[] = [];
  server.use(
    http.get('/api/admin/site-1/assets', ({ request }) => {
      const params = new URL(request.url).searchParams;
      const limit = Number(params.get('limit'));
      const offset = Number(params.get('offset'));
      requests.push(`${offset}:${limit}`);
      return HttpResponse.json({
        data: assets.slice(offset, offset + limit).map((id) => ({ id })),
        meta: {
          total: assets.length,
          limit,
          offset,
          hasMore: offset + limit < assets.length,
        },
      });
    }),
  );
  const user = userEvent.setup();
  const { queryClient } = renderWithProviders(<AssetNames />, {
    initialSiteId: 'site-1',
  });
  const shows = (text: string) =>
    waitFor(() => expect(screen.getByTestId('names').textContent).toBe(text));
  const more = () => user.click(screen.getByRole('button', { name: 'More' }));

  await shows('a b');
  await more();
  await shows('a b | c d');
  await more();
  await shows('a b | c d | e f');
  expect(requests).toEqual(['0:2', '2:2', '4:2']);

  // An upload puts a new asset first and moves the others down.
  assets = ['new', ...assets];
  requests.length = 0;
  invalidateAssetQueries(queryClient);
  await shows('new a | b c | d e');
  expect(requests).toEqual(['0:6']);

  // Loading on from there still asks for a single page.
  await more();
  await shows('new a | b c | d e | f g');
  expect(requests).toEqual(['0:6', '6:2']);

  // A shorter list drops the pages that no longer exist.
  assets = ['a', 'b', 'c'];
  invalidateAssetQueries(queryClient);
  await shows('a b | c');
});
