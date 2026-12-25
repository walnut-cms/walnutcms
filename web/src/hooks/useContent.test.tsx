import { QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { expect, it } from 'vitest';
import { AuthProvider } from '@/contexts/AuthContext';
import { createTestQueryClient } from '@/test/render';
import { server } from '@/test/server';
import { useContentEntry, useUpdateContentEntry } from './useContent';

const ref = { siteId: 'site-1', typeKey: 'article', entryId: 'entry-1' };

/** Opens an entry whose saved slug is `old`; saving stores `new`. */
async function openEntry() {
  let saved = 'old';
  let reads = 0;
  let holdNextRead: Promise<void> | undefined;
  const path = '/api/admin/site-1/content/article/entry-1';
  const detail = (slug: string) => ({ entry: { id: 'entry-1', slug } });
  server.use(
    http.get(path, async () => {
      reads += 1;
      const slug = saved;
      const hold = holdNextRead;
      holdNextRead = undefined;
      await hold;
      return HttpResponse.json(detail(slug));
    }),
    http.put(path, () => {
      saved = 'new';
      return HttpResponse.json(detail(saved));
    }),
  );

  const queryClient = createTestQueryClient();
  const { result } = renderHook(
    () => ({
      entry: useContentEntry(ref.siteId, ref.typeKey, ref.entryId),
      update: useUpdateContentEntry(),
    }),
    {
      wrapper: ({ children }) => (
        <QueryClientProvider client={queryClient}>
          <AuthProvider>{children}</AuthProvider>
        </QueryClientProvider>
      ),
    },
  );
  await waitFor(() => expect(result.current.entry.isSuccess).toBe(true));

  return {
    reads: () => reads,
    slug: () => result.current.entry.data?.entry.slug,
    isFetching: () => result.current.entry.isFetching,
    save: () =>
      act(async () => {
        await result.current.update.mutateAsync({ ...ref, payload: {} });
      }),
    /** Starts a read that answers only when the returned function runs. */
    startSlowRead: async () => {
      let release = () => {};
      holdNextRead = new Promise((resolve) => {
        release = resolve;
      });
      const before = reads;
      act(() => void result.current.entry.refetch());
      await waitFor(() => expect(reads).toBe(before + 1));
      return release;
    },
  };
}

it('does not read an entry again after saving it', async () => {
  const entry = await openEntry();
  await entry.save();
  await waitFor(() => expect(entry.slug()).toBe('new'));
  expect(entry.reads()).toBe(1);
});

it('keeps a save when an older read finishes after it', async () => {
  const entry = await openEntry();
  const finishOldRead = await entry.startSlowRead();
  await entry.save();
  await act(async () => finishOldRead());
  await waitFor(() => expect(entry.isFetching()).toBe(false));
  expect(entry.slug()).toBe('new');
});
