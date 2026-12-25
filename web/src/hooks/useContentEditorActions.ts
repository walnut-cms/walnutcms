import type { Dispatch } from 'react';
import { useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import { toast } from 'sonner';
import { buildDocumentForSave } from '@/components/editor/document';
import { i18n } from '@/i18n';
import type { ApiError, ContentEntryDetail, ContentSchema } from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import type { useConfirmDelete } from './useConfirmDelete';
import {
  useArchiveContentEntry,
  useCreateContentEntry,
  useDeleteContentEntry,
  useRestoreContentVersion,
  useTransitionContentEntry,
  useUpdateContentEntry,
} from './useContent';
import {
  type ContentEditorDraftAction,
  type ContentEditorDraftState,
} from './useContentEditorDraft';
import type { useUnsavedChangesGuard } from './useUnsavedChangesGuard';
import { useUsageConfirm } from './useUsage';

export function useContentEditorActions({
  siteId,
  typeKey,
  entryId,
  schema,
  draftState,
  dispatchDraft,
  hydrateEditorSnapshot,
  requestLeave,
  confirmDelete,
  detail,
  newEntryLocale,
  translationOf,
}: {
  siteId: string;
  typeKey: string;
  entryId: string;
  schema: ContentSchema;
  /** The saved entry, to tell which shared fields an edit changes. */
  detail?: ContentEntryDetail;
  /** Language a new entry is created in; empty means the site default. */
  newEntryLocale?: string;
  /** Entry a new entry translates; it joins that entry's group. */
  translationOf?: string;
  draftState: ContentEditorDraftState;
  dispatchDraft: Dispatch<ContentEditorDraftAction>;
  hydrateEditorSnapshot: (detail: ContentEntryDetail) => void;
  requestLeave: ReturnType<typeof useUnsavedChangesGuard>['requestLeave'];
  confirmDelete: ReturnType<typeof useConfirmDelete>['confirmDelete'];
}) {
  const navigate = useNavigate();
  const isEditing = Boolean(entryId);
  const {
    slug,
    documentState,
    taxonomyTermIds,
    scheduledAt,
    baseVersionId,
    detailChanges,
    isDirty,
  } = draftState;
  const [conflictDialogOpen, setConflictDialogOpen] = useState(false);
  const createContentEntry = useCreateContentEntry();
  const updateContentEntry = useUpdateContentEntry();
  const transitionContentEntry = useTransitionContentEntry();
  const restoreContentVersion = useRestoreContentVersion();
  const archiveContentEntry = useArchiveContentEntry();
  const deleteContentEntry = useDeleteContentEntry();
  const { confirmDeletion, confirmArchive } = useUsageConfirm(
    'content',
    confirmDelete,
  );

  const saveDraft = async (): Promise<boolean> => {
    const nextDocument = buildDocumentForSave(schema, documentState);
    const payload: Record<string, unknown> = {
      slug: slug.trim(),
      document: nextDocument,
      taxonomy_term_ids: taxonomyTermIds,
      // Only what was changed: the server keeps or fills in the rest.
      ...(detailChanges.author !== undefined && {
        author_id: detailChanges.author?.id ?? null,
      }),
      ...(detailChanges.showAuthor !== undefined && {
        show_author: detailChanges.showAuthor,
      }),
      ...(detailChanges.publishedAt !== undefined && {
        published_at: detailChanges.publishedAt || null,
      }),
    };

    try {
      if (isEditing) {
        if (!baseVersionId) {
          toast.error(i18n.t('content:actions.missingVersion'));
          return false;
        }
        const liveSiblingsKeepOldValues =
          sharedFieldsChanged(schema, detail, nextDocument) &&
          (detail?.translations ?? []).some(
            (translation) =>
              translation.entry_id !== entryId &&
              !translation.is_archived &&
              // A sibling being revised still has its old version live.
              (Boolean(translation.published_at) ||
                translation.stage_key === 'scheduled'),
          );
        payload.base_version_id = baseVersionId;
        const updatedDetail = await updateContentEntry.mutateAsync({
          siteId,
          typeKey,
          entryId,
          payload,
        });
        dispatchDraft({
          type: 'existingDraftSaved',
          baseVersionId: updatedDetail.draft_version?.id ?? null,
          saved: draftState,
        });
        toast.success(i18n.t('content:actions.draftSaved'));
        if (liveSiblingsKeepOldValues) {
          toast.warning(i18n.t('content:translations.sharedLiveWarning'));
        }
      } else {
        if (newEntryLocale) payload.locale = newEntryLocale;
        if (translationOf) payload.translation_of = translationOf;
        const createdEntry = await createContentEntry.mutateAsync({
          siteId,
          typeKey,
          payload,
        });
        dispatchDraft({ type: 'draftMarkedClean' });
        toast.success(i18n.t('content:actions.created'));
        // Going back must not reopen the form that just created the entry.
        navigate(`/content/${typeKey}/${createdEntry.entry.id}`, {
          replace: true,
        });
      }
      return true;
    } catch (error) {
      const apiError = error as Partial<ApiError>;
      if (apiError.code === 'content_version_conflict') {
        setConflictDialogOpen(true);
        return false;
      }
      if (apiError.code === 'revision_required') {
        toast.error(i18n.t('content:actions.startRevision'));
        return false;
      }
      if (apiError.code === 'unschedule_required') {
        toast.error(i18n.t('content:actions.unscheduleFirst'));
        return false;
      }
      toast.error(errorMessage(error, i18n.t('content:actions.saveFailed')));
      return false;
    }
  };

  // Saving again while a save is running joins it, so a double click or
  // Mod+S never creates the entry twice or conflicts with itself.
  const savingRef = useRef<Promise<boolean> | null>(null);
  /** Saves the draft; resolves whether it was saved. */
  const handleSave = (): Promise<boolean> => {
    savingRef.current ??= saveDraft().finally(() => {
      savingRef.current = null;
    });
    return savingRef.current;
  };

  const handleTransition = async (
    transitionKey: string,
    requiresSchedule: boolean,
  ) => {
    if (isDirty) {
      toast.error(i18n.t('content:actions.saveBeforeTransition'));
      return;
    }
    if (transitionKey !== 'start_revision' && !baseVersionId) {
      toast.error(i18n.t('content:actions.missingVersion'));
      return;
    }
    try {
      const updatedDetail = await transitionContentEntry.mutateAsync({
        siteId,
        typeKey,
        entryId,
        transitionKey,
        base_version_id: baseVersionId ?? undefined,
        scheduled_at: requiresSchedule && scheduledAt ? scheduledAt : undefined,
      });
      hydrateEditorSnapshot(updatedDetail);
      toast.success(i18n.t('content:actions.workflowUpdated'));
    } catch (error) {
      const apiError = error as Error & { code?: string };
      if (apiError.code === 'content_version_conflict') {
        setConflictDialogOpen(true);
        return;
      }
      toast.error(
        errorMessage(error, i18n.t('content:actions.workflowFailed')),
      );
    }
  };

  const restoreVersion = async (versionId: string) => {
    try {
      const restoredDetail = await restoreContentVersion.mutateAsync({
        siteId,
        typeKey,
        entryId,
        versionId,
      });
      hydrateEditorSnapshot(restoredDetail);
      toast.success(i18n.t('content:actions.restored'));
    } catch (error) {
      toast.error(errorMessage(error, i18n.t('content:actions.restoreFailed')));
    }
  };

  const handleRestoreVersion = (versionId: string) => {
    requestLeave(() => void restoreVersion(versionId));
  };

  const handleArchive = async (title: string) => {
    const confirmed = await confirmArchive([entryId], {
      title: i18n.t('content:actions.archiveTitle', { title }),
    });
    if (!confirmed) return;
    try {
      await archiveContentEntry.mutateAsync({ siteId, typeKey, entryId });
      dispatchDraft({ type: 'draftMarkedClean' });
      toast.success(i18n.t('content:actions.archived'));
      navigate(`/content/${typeKey}`);
    } catch (error) {
      toast.error(errorMessage(error, i18n.t('content:actions.archiveFailed')));
    }
  };

  const handleDelete = async (title: string) => {
    const confirmed = await confirmDeletion([entryId], {
      title: i18n.t('content:actions.deleteTitle', { title }),
    });
    if (!confirmed) return;
    try {
      await deleteContentEntry.mutateAsync({ siteId, typeKey, entryId });
      dispatchDraft({ type: 'draftMarkedClean' });
      toast.success(i18n.t('content:actions.deleted'));
      navigate('/archive');
    } catch (error) {
      toast.error(errorMessage(error, i18n.t('content:actions.deleteFailed')));
    }
  };

  return {
    handleSave,
    handleTransition,
    handleRestoreVersion,
    handleArchive,
    handleDelete,
    conflictDialogOpen,
    setConflictDialogOpen,
  };
}

/** Whether a save changes any field that is the same in every language. */
function sharedFieldsChanged(
  schema: ContentSchema,
  detail: ContentEntryDetail | undefined,
  nextDocument: Record<string, unknown>,
) {
  const saved = (detail?.draft_version?.document ?? {}) as Record<
    string,
    unknown
  >;
  return schema.fields.some(
    (field) =>
      field.shared &&
      JSON.stringify(saved[field.key] ?? null) !==
        JSON.stringify(nextDocument[field.key] ?? null),
  );
}
