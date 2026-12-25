import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { Profiler } from 'react';
import { Link, Route, Routes } from 'react-router';
import { toast } from 'sonner';
import { describe, expect, it, vi } from 'vitest';
import { CoverImageField } from '@/components/editor/CoverImageField';
import type { Asset } from '@/lib/api';
import { renderWithProviders } from '@/test/render';
import { server } from '@/test/server';
import { ContentEditor } from './ContentEditor';

describe('ContentEditor page', () => {
  const readOnlyEntryDetail = (stage: 'published' | 'scheduled') => ({
    entry: {
      id: 'entry-1',
      site_id: 'site-1',
      content_type_id: 'content-type-article',
      slug: 'hello-world',
      display_title: 'Hello World',
      current_stage_key: stage,
      draft_version_id: 'version-2',
      published_version_id: 'version-1',
      scheduled_version_id: stage === 'scheduled' ? 'version-2' : null,
      published_at: '2026-01-01T00:00:00Z',
      scheduled_at: stage === 'scheduled' ? '2026-08-20T12:00:00Z' : null,
      is_archived: false,
      archived_at: null,
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-02T00:00:00Z',
    },
    content_type: {
      id: 'content-type-article',
      site_id: 'site-1',
      key: 'article',
      name: 'Article',
      name_plural: 'Articles',
      schema: {
        fields: [
          { key: 'title', label: 'Title', type: 'text', required: true },
          { key: 'content', label: 'Content', type: 'rich_text' },
          {
            key: 'sections',
            label: 'Sections',
            type: 'block_list',
            blocks: [
              {
                key: 'text',
                label: 'Text',
                fields: [{ key: 'body', label: 'Body', type: 'rich_text' }],
              },
            ],
          },
        ],
      },
      taxonomies: [],
    },
    draft_version: {
      id: 'version-2',
      version_number: 2,
      document: {
        title: 'Hello World',
        content: { type: 'doc', content: [{ type: 'paragraph' }] },
        sections: [
          {
            id: 'section-1',
            _blockType: 'text',
            body: { type: 'doc', content: [{ type: 'paragraph' }] },
          },
        ],
      },
      taxonomy_snapshot: {},
      created_at: '2026-01-02T00:00:00Z',
    },
    published_version: {
      id: 'version-1',
      version_number: 1,
      document: {
        title: 'Hello World',
        content: { type: 'doc', content: [{ type: 'paragraph' }] },
        sections: [
          {
            id: 'section-1',
            _blockType: 'text',
            body: { type: 'doc', content: [{ type: 'paragraph' }] },
          },
        ],
      },
      taxonomy_snapshot: {},
      created_at: '2026-01-01T00:00:00Z',
    },
    draft_taxonomies: {},
    published_taxonomies: {},
  });

  it.each([
    {
      stage: 'published' as const,
      transition: {
        key: 'start_revision',
        name: 'Start revision',
        from_stage_key: 'published',
        to_stage_key: 'draft',
        allowed_roles: ['admin'],
      },
      action: /Start revision/i,
      reason: /live version stays public/i,
    },
    {
      stage: 'scheduled' as const,
      transition: {
        key: 'unschedule',
        name: 'Unschedule and edit',
        from_stage_key: 'scheduled',
        to_stage_key: 'draft',
        allowed_roles: ['admin'],
      },
      action: /Unschedule and edit/i,
      reason: /Unschedule it before editing/i,
    },
  ])(
    'makes $stage entries fully read-only with an explicit action',
    async ({ stage, transition, action, reason }) => {
      server.use(
        http.get('/api/admin/site-1/content/article/entry-1', () =>
          HttpResponse.json({ data: readOnlyEntryDetail(stage) }),
        ),
        http.get('/api/admin/site-1/workflows', () =>
          HttpResponse.json({
            data: [
              {
                key: 'editorial_default',
                name: 'Editorial workflow',
                stages: [],
                transitions: [transition],
              },
            ],
          }),
        ),
      );

      renderWithProviders(
        <Routes>
          <Route
            path="/content/:typeKey/:entryId"
            element={<ContentEditor />}
          />
        </Routes>,
        { route: '/content/article/entry-1', initialSiteId: 'site-1' },
      );

      expect(await screen.findByText(reason)).toBeInTheDocument();
      expect(screen.getByLabelText('Title')).toBeDisabled();
      expect(screen.getByLabelText('Slug')).toBeDisabled();
      expect(await screen.findByLabelText('Content')).toHaveAttribute(
        'contenteditable',
        'false',
      );
      expect(await screen.findByLabelText('Body')).toHaveAttribute(
        'contenteditable',
        'false',
      );
      expect(
        screen.queryByRole('button', { name: 'Save draft' }),
      ).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: action })).toBeEnabled();
    },
  );

  it('loads history and comparisons only when opened', async () => {
    let histories = 0;
    let comparisons = 0;
    const user = userEvent.setup();
    server.use(
      http.get('/api/admin/site-1/content/article/entry-1/versions', () => {
        histories += 1;
        return HttpResponse.json({
          data: [2, 1].map((n) => ({
            id: `version-${n}`,
            version_number: n,
            transition_kind: 'save',
            stage_key: 'draft',
            created_at: '2026-01-01T00:00:00Z',
          })),
          meta: { total: 2, limit: 20 },
        });
      }),
      http.get(
        '/api/admin/site-1/content/article/entry-1/versions/compare',
        () => {
          comparisons += 1;
          return HttpResponse.json({
            data: {
              base_version: { document: {} },
              target_version: { document: {} },
              changed_field_keys: [],
              changed_taxonomy_keys: [],
            },
          });
        },
      ),
    );
    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      { route: '/content/article/entry-1', initialSiteId: 'site-1' },
    );
    await screen.findByDisplayValue('Hello World');
    expect(histories).toBe(0);
    expect(comparisons).toBe(0);
    await user.click(
      await screen.findByRole('button', { name: 'Show version history' }),
    );
    await screen.findByText('v2');
    expect(histories).toBe(1);
    expect(comparisons).toBe(0);
    await user.click(screen.getByRole('tab', { name: 'Compare' }));
    await waitFor(() => expect(comparisons).toBe(1));
  });

  it('does not mark hydrated rich text as an unsaved user edit', async () => {
    const user = userEvent.setup();

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
        <Route path="/content/:typeKey" element={<div>Content list</div>} />
      </Routes>,
      {
        route: '/content/article/entry-1',
        initialSiteId: 'site-1',
      },
    );

    await waitFor(() =>
      expect(screen.getByDisplayValue('Hello World')).toBeInTheDocument(),
    );
    await user.click(screen.getByRole('link', { name: 'Article' }));

    expect(await screen.findByText('Content list')).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: /Discard unsaved changes/i }),
    ).not.toBeInTheDocument();
  });

  it('submits the loaded draft version with workflow transitions', async () => {
    const user = userEvent.setup();
    let transitionBody: Record<string, unknown> | undefined;
    const transitionedDetail = {
      ...readOnlyEntryDetail('published'),
      entry: {
        ...readOnlyEntryDetail('published').entry,
        current_stage_key: 'in_review',
      },
    };
    server.use(
      http.post(
        '/api/admin/site-1/content/article/entry-1/transitions/submit_for_review',
        async ({ request }) => {
          transitionBody = (await request.json()) as Record<string, unknown>;
          return HttpResponse.json({ data: transitionedDetail });
        },
      ),
    );

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      { route: '/content/article/entry-1', initialSiteId: 'site-1' },
    );

    // Publish is the main action; other workflow steps are in its menu.
    await user.click(
      await screen.findByRole('button', { name: 'More workflow actions' }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: /Submit for review/i }),
    );
    await waitFor(() =>
      expect(transitionBody).toMatchObject({ base_version_id: 'version-2' }),
    );
  });

  it('keeps the conflict token bound to the locally hydrated draft', async () => {
    const user = userEvent.setup();
    let remoteVersionId = 'version-2';
    let detailRequests = 0;
    const submittedBaseVersionIds: unknown[] = [];

    const buildDetail = (versionId: string, title: string) => {
      const detail = readOnlyEntryDetail('published');
      return {
        ...detail,
        entry: {
          ...detail.entry,
          current_stage_key: 'draft' as const,
          draft_version_id: versionId,
        },
        draft_version: {
          ...detail.draft_version,
          id: versionId,
          document: {
            ...detail.draft_version.document,
            title,
          },
        },
      };
    };

    server.use(
      http.get('/api/admin/site-1/content/article/entry-1', () => {
        detailRequests += 1;
        return HttpResponse.json({
          data: buildDetail(remoteVersionId, 'Remote title'),
        });
      }),
      http.put(
        '/api/admin/site-1/content/article/entry-1',
        async ({ request }) => {
          const body = (await request.json()) as Record<string, unknown>;
          submittedBaseVersionIds.push(body.base_version_id);
          const savedVersionId = `version-saved-${submittedBaseVersionIds.length}`;
          return HttpResponse.json({
            data: buildDetail(
              savedVersionId,
              String(
                (body.document as Record<string, unknown> | undefined)?.title,
              ),
            ),
          });
        },
      ),
    );

    const { queryClient } = renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      {
        route: '/content/article/entry-1',
        initialSiteId: 'site-1',
      },
    );

    const titleInput = await screen.findByDisplayValue('Remote title');
    await user.clear(titleInput);
    await user.type(titleInput, 'Local title');

    remoteVersionId = 'version-3';
    await queryClient.refetchQueries({
      queryKey: ['content-entry', 'site-1', 'article', 'entry-1'],
      exact: true,
    });
    await waitFor(() => expect(detailRequests).toBeGreaterThanOrEqual(2));
    expect(screen.getByDisplayValue('Local title')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Save draft' }));
    await waitFor(() => expect(submittedBaseVersionIds).toEqual(['version-2']));

    await user.clear(screen.getByDisplayValue('Local title'));
    await user.type(screen.getByLabelText('Title'), 'Saved again');
    await user.click(screen.getByRole('button', { name: 'Save draft' }));
    await waitFor(() =>
      expect(submittedBaseVersionIds).toEqual(['version-2', 'version-saved-1']),
    );
  });

  it('hydrates the new draft snapshot after starting a revision', async () => {
    const user = userEvent.setup();
    const initialDetail = readOnlyEntryDetail('published');
    let currentDetail = {
      ...initialDetail,
      entry: {
        ...initialDetail.entry,
        current_stage_key: String(initialDetail.entry.current_stage_key),
      },
    };
    const submittedBaseVersionIds: unknown[] = [];

    server.use(
      http.get('/api/admin/site-1/content/article/entry-1', () =>
        HttpResponse.json({ data: currentDetail }),
      ),
      http.get('/api/admin/site-1/workflows', () =>
        HttpResponse.json({
          data: [
            {
              key: 'editorial_default',
              name: 'Editorial workflow',
              stages: [],
              transitions: [
                {
                  key: 'start_revision',
                  name: 'Start revision',
                  from_stage_key: 'published',
                  to_stage_key: 'draft',
                  allowed_roles: ['admin'],
                },
              ],
            },
          ],
        }),
      ),
      http.post(
        '/api/admin/site-1/content/article/entry-1/transitions/start_revision',
        () => {
          currentDetail = {
            ...initialDetail,
            entry: {
              ...initialDetail.entry,
              current_stage_key: 'draft',
              draft_version_id: 'version-3',
            },
            draft_version: {
              ...initialDetail.draft_version,
              id: 'version-3',
              version_number: 3,
              document: {
                ...initialDetail.draft_version.document,
                title: 'Revision draft',
              },
            },
          };
          return HttpResponse.json({ data: currentDetail });
        },
      ),
      http.put(
        '/api/admin/site-1/content/article/entry-1',
        async ({ request }) => {
          const body = (await request.json()) as Record<string, unknown>;
          submittedBaseVersionIds.push(body.base_version_id);
          return HttpResponse.json({ data: currentDetail });
        },
      ),
    );

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      { route: '/content/article/entry-1', initialSiteId: 'site-1' },
    );

    await user.click(
      await screen.findByRole('button', { name: /Start revision/i }),
    );
    expect(await screen.findByDisplayValue('Revision draft')).toBeEnabled();

    await user.click(screen.getByRole('button', { name: 'Save draft' }));
    await waitFor(() => expect(submittedBaseVersionIds).toEqual(['version-3']));
  });

  it('hydrates the restored version before the next save', async () => {
    const user = userEvent.setup();
    const publishedDetail = readOnlyEntryDetail('published');
    let currentDetail = {
      ...publishedDetail,
      entry: {
        ...publishedDetail.entry,
        current_stage_key: 'draft',
      },
    };
    const submittedBaseVersionIds: unknown[] = [];

    server.use(
      http.get('/api/admin/site-1/content/article/entry-1', () =>
        HttpResponse.json({ data: currentDetail }),
      ),
      http.post(
        '/api/admin/site-1/content/article/entry-1/versions/:versionId/restore',
        () => {
          currentDetail = {
            ...currentDetail,
            entry: {
              ...currentDetail.entry,
              draft_version_id: 'version-restored',
            },
            draft_version: {
              ...currentDetail.draft_version,
              id: 'version-restored',
              version_number: 3,
              document: {
                ...currentDetail.draft_version.document,
                title: 'Restored title',
              },
            },
          };
          return HttpResponse.json({ data: currentDetail });
        },
      ),
      http.put(
        '/api/admin/site-1/content/article/entry-1',
        async ({ request }) => {
          const body = (await request.json()) as Record<string, unknown>;
          submittedBaseVersionIds.push(body.base_version_id);
          return HttpResponse.json({ data: currentDetail });
        },
      ),
    );

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      { route: '/content/article/entry-1', initialSiteId: 'site-1' },
    );

    await screen.findByDisplayValue('Hello World');
    if (screen.queryByRole('button', { name: 'Show version history' })) {
      await user.click(
        await screen.findByRole('button', { name: 'Show version history' }),
      );
    }
    // Nothing was edited, so restoring has no unsaved changes to warn about.
    await user.click(
      (await screen.findAllByRole('button', { name: /^Restore$/i }))[0],
    );
    expect(
      screen.queryByRole('button', { name: /Leave without saving/i }),
    ).not.toBeInTheDocument();
    expect(await screen.findByDisplayValue('Restored title')).toBeEnabled();

    await user.click(screen.getByRole('button', { name: 'Save draft' }));
    await waitFor(() =>
      expect(submittedBaseVersionIds).toEqual(['version-restored']),
    );
  });

  it('confirms before restoring over unsaved local edits', async () => {
    const user = userEvent.setup();
    let restoreRequests = 0;
    const restoredDetail = {
      ...readOnlyEntryDetail('published'),
      entry: {
        ...readOnlyEntryDetail('published').entry,
        current_stage_key: 'draft',
        published_version_id: null,
        published_at: null,
      },
      draft_version: {
        ...readOnlyEntryDetail('published').draft_version,
        id: 'version-restored',
        document: {
          ...readOnlyEntryDetail('published').draft_version.document,
          title: 'Restored title',
        },
      },
    };
    server.use(
      http.post(
        '/api/admin/site-1/content/article/entry-1/versions/:versionId/restore',
        () => {
          restoreRequests += 1;
          return HttpResponse.json({ data: restoredDetail });
        },
      ),
    );

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      { route: '/content/article/entry-1', initialSiteId: 'site-1' },
    );

    const titleInput = await screen.findByDisplayValue('Hello World');
    await user.clear(titleInput);
    await user.type(titleInput, 'Unsaved title');
    if (screen.queryByRole('button', { name: 'Show version history' })) {
      await user.click(
        await screen.findByRole('button', { name: 'Show version history' }),
      );
    }
    await user.click(
      (await screen.findAllByRole('button', { name: /^Restore$/i }))[0],
    );

    expect(
      await screen.findByRole('heading', { name: /Discard unsaved changes/i }),
    ).toBeInTheDocument();
    expect(restoreRequests).toBe(0);

    await user.click(screen.getByRole('button', { name: /Keep editing/i }));
    expect(screen.getByDisplayValue('Unsaved title')).toBeInTheDocument();
    expect(restoreRequests).toBe(0);

    if (screen.queryByRole('button', { name: 'Show version history' })) {
      await user.click(
        await screen.findByRole('button', { name: 'Show version history' }),
      );
    }
    await user.click(
      (await screen.findAllByRole('button', { name: /^Restore$/i }))[0],
    );
    await user.click(
      screen.getByRole('button', { name: /Leave without saving/i }),
    );

    await waitFor(() => expect(restoreRequests).toBe(1));
    expect(await screen.findByDisplayValue('Restored title')).toBeEnabled();
  });

  it('loads a referenced featured asset outside the first asset page', async () => {
    let detailRequests = 0;
    server.use(
      http.get('/api/admin/site-1/assets', () =>
        HttpResponse.json({
          data: [],
          meta: { total: 101, limit: 100, offset: 0, hasMore: true },
        }),
      ),
      http.get('/api/admin/site-1/assets/asset-1', () => {
        detailRequests += 1;
        return HttpResponse.json({
          data: {
            id: 'asset-1',
            site_id: 'site-1',
            filename: 'hero.png',
            storage_key: 'uploads/hero.png',
            url: 'https://cdn.example.com/hero.png',
            mime_type: 'image/png',
            size_bytes: 1024,
            width: 100,
            height: 100,
            alt_text: 'Hero beyond page one',
            uploaded_by: 'admin@example.com',
            created_at: '2026-01-01T00:00:00Z',
          },
        });
      }),
    );

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      {
        route: '/content/article/entry-1',
        initialSiteId: 'site-1',
      },
    );

    expect(
      await screen.findByRole('img', { name: 'Hero beyond page one' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Remove image' }),
    ).toBeInTheDocument();
    expect(detailRequests).toBe(1);
  });

  it('clears a locally selected featured image when the selected value changes', () => {
    const selectedAsset: Asset = {
      id: 'asset-1',
      site_id: 'site-1',
      filename: 'hero.png',
      storage_key: 'uploads/hero.png',
      url: 'https://cdn.example.com/hero.png',
      mime_type: 'image/png',
      size_bytes: 1024,
      width: 100,
      height: 100,
      alt_text: 'Hero',
      uploaded_by: 'admin@example.com',
      created_at: '2026-01-01T00:00:00Z',
    };
    const onChange = vi.fn();
    const { rerender } = render(
      <CoverImageField
        siteId="site-1"
        label="Featured image"
        selectedAssetId="asset-1"
        selectedAsset={selectedAsset}
        onChange={onChange}
      />,
    );

    expect(screen.getByRole('img', { name: 'Hero' })).toBeInTheDocument();

    rerender(
      <CoverImageField
        siteId="site-1"
        label="Featured image"
        selectedAssetId=""
        onChange={onChange}
      />,
    );

    expect(screen.queryByRole('img', { name: 'Hero' })).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Remove image' }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Add featured image' }),
    ).toBeInTheDocument();
  });

  it('renders version history and restores an older version', async () => {
    const user = userEvent.setup();

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      {
        route: '/content/article/entry-1',
        initialSiteId: 'site-1',
      },
    );

    await screen.findByDisplayValue('Hello World');
    await user.click(
      await screen.findByRole('button', { name: 'Show version history' }),
    );
    await waitFor(() => expect(screen.getByText('v2')).toBeInTheDocument());

    if (screen.queryByRole('button', { name: 'Show version history' })) {
      await user.click(
        await screen.findByRole('button', { name: 'Show version history' }),
      );
    }
    await user.click(
      (await screen.findAllByRole('button', { name: /^Restore$/i }))[0],
    );

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Version restored as draft'),
    );
  });

  it('reviews AI metadata before applying it to the local draft', async () => {
    const user = userEvent.setup();

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      {
        route: '/content/article/entry-1',
        initialSiteId: 'site-1',
      },
    );

    await waitFor(() =>
      expect(screen.getByDisplayValue('Hello World')).toBeInTheDocument(),
    );

    await user.click(screen.getByRole('button', { name: /^AI assist$/i }));
    await user.click(await screen.findByRole('button', { name: 'Generate' }));

    expect(
      await screen.findByText(/Generated SEO description/),
    ).toBeInTheDocument();

    // The new dialog auto-selects the first value for each field.
    // Click "Apply" to commit them all.
    await user.click(
      screen.getByRole('button', {
        name: /Apply/i,
      }),
    );

    await waitFor(() =>
      expect(
        screen.getByDisplayValue('AI Generated Title'),
      ).toBeInTheDocument(),
    );
    // The new dialog auto-selects all fields, including slug
    expect(screen.getByDisplayValue('ai-generated-title')).toBeInTheDocument();
  });

  it('hides AI controls when OpenAI is unavailable', async () => {
    server.use(
      http.get('/api/admin/sites', () =>
        HttpResponse.json([
          {
            id: 'site-1',
            name: 'Primary Site',
            domain: 'example.com',
            description: 'Primary site',
            logo_url: '',
            storage_provider: 'r2',
            is_active: true,
            ai_available: false,
            created_at: '2026-01-01T00:00:00Z',
          },
        ]),
      ),
    );

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
      </Routes>,
      {
        route: '/content/article/entry-1',
        initialSiteId: 'site-1',
      },
    );

    await waitFor(() =>
      expect(screen.getByDisplayValue('Hello World')).toBeInTheDocument(),
    );

    expect(
      screen.queryByRole('button', { name: /^AI assist$/i }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /AI title suggestions/i }),
    ).not.toBeInTheDocument();
  });

  it('warns before leaving with unsaved changes', async () => {
    const user = userEvent.setup();

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
        <Route path="/content/:typeKey" element={<div>Content list</div>} />
      </Routes>,
      {
        route: '/content/article/entry-1',
        initialSiteId: 'site-1',
      },
    );

    const titleInput = await screen.findByDisplayValue('Hello World');
    await user.clear(titleInput);
    await user.type(titleInput, 'Changed title');

    await user.click(screen.getByRole('link', { name: 'Article' }));

    expect(
      await screen.findByRole('heading', {
        name: /Discard unsaved changes/i,
      }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Keep editing/i }));
    expect(screen.getByDisplayValue('Changed title')).toBeInTheDocument();

    await user.click(screen.getByRole('link', { name: 'Article' }));
    await user.click(
      screen.getByRole('button', { name: /Leave without saving/i }),
    );

    expect(await screen.findByText('Content list')).toBeInTheDocument();
  });

  it('keeps scheduling changes pending until the transition succeeds', async () => {
    const user = userEvent.setup();
    let workflowRequested = false;
    server.use(
      http.get('/api/admin/site-1/workflows', () => {
        workflowRequested = true;
        return HttpResponse.json({
          data: [
            {
              key: 'editorial_default',
              name: 'Editorial workflow',
              stages: [],
              transitions: [
                {
                  key: 'schedule_from_published',
                  name: 'Schedule',
                  from_stage_key: 'published',
                  to_stage_key: 'scheduled',
                  allowed_roles: ['admin'],
                  requires_schedule: true,
                },
                {
                  key: 'schedule_from_draft',
                  name: 'Schedule',
                  from_stage_key: 'draft',
                  to_stage_key: 'scheduled',
                  allowed_roles: ['admin'],
                  requires_schedule: true,
                },
              ],
            },
          ],
        });
      }),
    );

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey/:entryId" element={<ContentEditor />} />
        <Route path="/content/:typeKey" element={<div>Content list</div>} />
      </Routes>,
      {
        route: '/content/article/entry-1',
        initialSiteId: 'site-1',
      },
    );

    await screen.findByDisplayValue('Hello World');
    await waitFor(() => expect(workflowRequested).toBe(true));
    await user.click(
      await screen.findByRole('button', { name: 'Select date and time' }),
    );
    const availableDate = within(await screen.findByRole('grid'))
      .getAllByRole('button')
      .find((button) => !button.hasAttribute('disabled'));
    expect(availableDate).toBeDefined();
    await user.click(availableDate!);

    await user.click(screen.getByRole('button', { name: 'Save draft' }));
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Draft saved'),
    );

    await user.click(screen.getByRole('link', { name: 'Article' }));
    expect(
      await screen.findByRole('heading', {
        name: /Discard unsaved changes/i,
      }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Keep editing/i }));
    await waitFor(() =>
      expect(
        screen.queryByRole('heading', { name: /Discard unsaved changes/i }),
      ).not.toBeInTheDocument(),
    );
    await user.click(screen.getByRole('button', { name: 'Schedule' }));
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith('Workflow updated'),
    );
    await screen.findByText(/This entry is scheduled/i);

    await user.click(screen.getByRole('link', { name: 'Article' }));
    expect(await screen.findByText('Content list')).toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: /Discard unsaved changes/i }),
    ).not.toBeInTheDocument();
  });

  it('defers scheduling controls until a new entry has been created', async () => {
    server.use(
      http.get('/api/admin/site-1/workflows', () =>
        HttpResponse.json({
          data: [
            {
              key: 'editorial_default',
              name: 'Editorial workflow',
              stages: [],
              transitions: [
                {
                  key: 'schedule_from_draft',
                  name: 'Schedule',
                  from_stage_key: 'draft',
                  to_stage_key: 'scheduled',
                  allowed_roles: ['admin'],
                  requires_schedule: true,
                },
              ],
            },
          ],
        }),
      ),
    );

    renderWithProviders(
      <Routes>
        <Route path="/content/:typeKey" element={<ContentEditor />} />
      </Routes>,
      {
        route: '/content/article',
        initialSiteId: 'site-1',
      },
    );

    await screen.findByRole('button', { name: 'Save draft' });
    expect(
      screen.queryByRole('button', { name: 'Select date and time' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Schedule' }),
    ).not.toBeInTheDocument();
  });

  describe('with several entries and languages', () => {
    const draftDetail = (id: string, title: string, versionNumber = 2) => {
      const detail = readOnlyEntryDetail('published');
      return {
        ...detail,
        entry: {
          ...detail.entry,
          id,
          locale: 'en',
          current_stage_key: 'draft',
          is_archived: false,
        },
        content_type: {
          ...detail.content_type,
          is_localized: true,
          schema: {
            fields: [
              { key: 'title', label: 'Title', type: 'text', required: true },
              { key: 'excerpt', label: 'Excerpt', type: 'textarea' },
            ],
          },
        },
        draft_version: {
          ...detail.draft_version,
          id: `${id}-version-${versionNumber}`,
          version_number: versionNumber,
          document: { title, excerpt: 'English summary' } as Record<
            string,
            unknown
          >,
        },
        translations: [],
      };
    };
    const serveEntry = (detail: ReturnType<typeof draftDetail>) =>
      http.get(`/api/admin/site-1/content/article/${detail.entry.id}`, () =>
        HttpResponse.json({ data: detail }),
      );
    const serveLanguages = () => [
      http.get('/api/admin/site-1/locales', () =>
        HttpResponse.json({
          data: [
            { code: 'en', name: 'English', is_default: true, position: 0 },
            { code: 'fr', name: 'French', is_default: false, position: 1 },
          ],
        }),
      ),
      http.get('/api/admin/site-1/content-types/article', () =>
        HttpResponse.json({ data: draftDetail('entry-1', '').content_type }),
      ),
    ];
    const renderEditor = (route: string) =>
      renderWithProviders(
        <>
          <Link to="/content/article/entry-2">Second entry</Link>
          <Routes>
            <Route path="/content/:typeKey/new" element={<ContentEditor />} />
            <Route
              path="/content/:typeKey/:entryId"
              element={<ContentEditor />}
            />
          </Routes>
        </>,
        { route, initialSiteId: 'site-1' },
      );

    it('opens each entry with its own draft', async () => {
      const user = userEvent.setup();
      server.use(
        serveEntry(draftDetail('entry-1', 'First entry')),
        http.get('/api/admin/site-1/content/article/entry-2', () =>
          HttpResponse.json(
            { error: { code: 'internal', message: 'Out of order' } },
            { status: 500 },
          ),
        ),
      );
      renderEditor('/content/article/entry-1');
      await screen.findByDisplayValue('First entry');

      await user.click(screen.getByRole('link', { name: 'Second entry' }));

      expect(
        await screen.findByText('Failed to load this entry'),
      ).toBeInTheDocument();
      expect(screen.getByText('Out of order')).toBeInTheDocument();
      expect(screen.queryByDisplayValue('First entry')).not.toBeInTheDocument();

      server.use(serveEntry(draftDetail('entry-2', 'The second')));
      await user.click(screen.getByRole('button', { name: 'Retry' }));
      expect(await screen.findByDisplayValue('The second')).toBeEnabled();
    });

    it('shows a newer draft saved elsewhere unless there are edits', async () => {
      const user = userEvent.setup();
      server.use(serveEntry(draftDetail('entry-1', 'Version two', 2)));
      const { queryClient } = renderEditor('/content/article/entry-1');
      await screen.findByDisplayValue('Version two');
      const refetch = () =>
        queryClient.refetchQueries({ queryKey: ['content-entry'] });

      server.use(serveEntry(draftDetail('entry-1', 'Version three', 3)));
      await refetch();
      const title = await screen.findByDisplayValue('Version three');

      await user.type(title, ' edited');
      server.use(serveEntry(draftDetail('entry-1', 'Version four', 4)));
      await refetch();
      expect(
        screen.getByDisplayValue('Version three edited'),
      ).toBeInTheDocument();
    });

    it('makes an archived entry read-only', async () => {
      const detail = draftDetail('entry-1', 'Old news');
      detail.entry.is_archived = true;
      server.use(
        serveEntry({
          ...detail,
          preview: { available: true },
        } as typeof detail),
      );
      renderEditor('/content/article/entry-1');

      expect(await screen.findByDisplayValue('Old news')).toBeDisabled();
      expect(screen.getByText(/This entry is archived/)).toBeInTheDocument();
      for (const name of [/Save draft/, /^Publish$/, /Preview/]) {
        expect(screen.queryByRole('button', { name })).not.toBeInTheDocument();
      }
    });

    it('saves the author and byline only when they are changed', async () => {
      const user = userEvent.setup();
      const draft = draftDetail('entry-1', 'Launch');
      const detail = {
        ...draft,
        author: { id: 'user-1', name: 'Admin' },
        content_type: { ...draft.content_type, bylines_enabled: true },
      };
      const saves: Record<string, unknown>[] = [];
      server.use(
        serveEntry(detail),
        http.put(
          '/api/admin/site-1/content/article/entry-1',
          async ({ request }) => {
            saves.push((await request.json()) as Record<string, unknown>);
            return HttpResponse.json({ data: detail });
          },
        ),
      );
      renderEditor('/content/article/entry-1');

      await user.type(await screen.findByLabelText('Title'), '!');
      await user.click(screen.getByRole('button', { name: 'Save draft' }));
      await waitFor(() => expect(saves).toHaveLength(1));
      for (const key of ['author_id', 'show_author', 'published_at']) {
        expect(saves[0]).not.toHaveProperty(key);
      }

      await user.click(screen.getByRole('combobox', { name: 'Author' }));
      await user.click(await screen.findByText('Ada Writer'));
      await user.click(
        screen.getByRole('switch', { name: 'Show author to readers' }),
      );
      await user.click(screen.getByRole('button', { name: 'Save draft' }));
      await waitFor(() => expect(saves).toHaveLength(2));
      expect(saves[1]).toMatchObject({
        author_id: 'user-2',
        show_author: false,
      });
      expect(saves[1]).not.toHaveProperty('published_at');
    });

    it('opens the only entry of a type without a slug or a list', async () => {
      const detail = draftDetail('entry-1', 'Home');
      server.use(
        serveEntry({
          ...detail,
          content_type: { ...detail.content_type, is_single: true },
        } as typeof detail),
      );
      renderEditor('/content/article/entry-1');

      expect(await screen.findByDisplayValue('Home')).toBeInTheDocument();
      expect(screen.queryByLabelText('Slug')).not.toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'Dashboard' })).toHaveAttribute(
        'href',
        '/',
      );
    });

    it('creates an entry once however often it is saved meanwhile', async () => {
      const user = userEvent.setup();
      let created = 0;
      let finish = () => {};
      const saved = new Promise<void>((resolve) => {
        finish = resolve;
      });
      server.use(
        ...serveLanguages(),
        serveEntry(draftDetail('entry-9', 'Fresh')),
        http.post('/api/admin/site-1/content/article', async () => {
          created += 1;
          await saved;
          return HttpResponse.json(
            { data: draftDetail('entry-9', 'Fresh') },
            { status: 201 },
          );
        }),
      );
      renderEditor('/content/article/new?locale=fr');

      await user.type(await screen.findByLabelText('Title'), 'Fresh');
      const save = screen.getByRole('button', { name: 'Save draft' });
      await user.click(save);
      await user.click(save);
      await user.keyboard('{Control>}s{/Control}');
      finish();

      expect(
        await screen.findByRole('heading', { name: 'Hello World' }),
      ).toBeInTheDocument();
      expect(created).toBe(1);
    });

    it('keeps what was typed while the AI translation ran', async () => {
      const user = userEvent.setup();
      let answer = () => {};
      const answered = new Promise<void>((resolve) => {
        answer = resolve;
      });
      server.use(
        ...serveLanguages(),
        serveEntry(draftDetail('entry-1', 'English title')),
        http.post('/api/admin/site-1/ai/translate', async () => {
          await answered;
          return HttpResponse.json({
            data: {
              source_locale: 'en',
              target_locale: 'fr',
              fields: { title: 'Titre machine', excerpt: 'Résumé machine' },
              failed_fields: [],
            },
          });
        }),
      );
      renderEditor('/content/article/new?translationOf=entry-1&locale=fr');

      const title = await screen.findByDisplayValue('English title');
      await user.clear(title);
      await user.type(title, 'Mon titre');
      answer();

      expect(
        await screen.findByDisplayValue('Résumé machine'),
      ).toBeInTheDocument();
      expect(screen.getByDisplayValue('Mon titre')).toBeInTheDocument();
    });
  });
});

it('defers editor options and profiles typing without background list requests', async () => {
  let assetLists = 0;
  let termLists = 0;
  const durations: number[] = [];
  server.use(
    http.get('/api/admin/site-1/assets', () => {
      assetLists++;
      return HttpResponse.json({
        data: [],
        meta: { total: 0, limit: 100, offset: 0, hasMore: false },
      });
    }),
    http.get('/api/admin/site-1/taxonomies/:key/terms', () => {
      termLists++;
      return HttpResponse.json({ data: [] });
    }),
  );
  renderWithProviders(
    <Routes>
      <Route
        path="/content/:typeKey/new"
        element={
          <Profiler
            id="editor"
            onRender={(_id, phase, duration) => {
              if (phase !== 'mount') durations.push(duration);
            }}
          >
            <ContentEditor />
          </Profiler>
        }
      />
    </Routes>,
    { initialSiteId: 'site-1', route: '/content/article/new' },
  );
  const title = await screen.findByRole('textbox', {
    name: 'Title',
  });
  durations.length = 0;
  await userEvent.type(title, 'Performance audit');
  expect(title).toHaveValue('Performance audit');
  expect(assetLists).toBe(0);
  expect(termLists).toBe(0);
  console.info('Editor typing profile', {
    commits: durations.length,
    totalRenderMs: durations.reduce((sum, value) => sum + value, 0),
    maxRenderMs: Math.max(0, ...durations),
  });
});
