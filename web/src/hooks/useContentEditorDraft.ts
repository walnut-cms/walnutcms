import { useCallback, useEffect, useReducer, useRef } from 'react';
import type { AuthorOption, ContentEntryDetail } from '@/lib/api';
import { toScheduleInstant } from '@/lib/scheduleTime';

/** What the person changed of the entry's author and public date. */
export interface VersionDetailChanges {
  author?: AuthorOption | null;
  showAuthor?: boolean;
  /** UTC ISO instant, or '' to use the first publish. */
  publishedAt?: string;
}

export interface ContentEditorDraftState {
  slug: string;
  documentState: Record<string, unknown>;
  taxonomyTermIds: Record<string, string[]>;
  /** UTC ISO instant, or '' when unscheduled. */
  scheduledAt: string;
  baseVersionId: string | null;
  /** Empty when author and date are as saved. */
  detailChanges: VersionDetailChanges;
  isDirty: boolean;
  isScheduleDirty: boolean;
}

export type ContentEditorDraftAction =
  | {
      type: 'hydrated';
      value: Omit<
        ContentEditorDraftState,
        'detailChanges' | 'isDirty' | 'isScheduleDirty'
      >;
    }
  | { type: 'defaultsApplied'; value: Record<string, unknown> }
  | {
      /** A new entry prefilled from another, such as a new translation. */
      type: 'seeded';
      value: Pick<
        ContentEditorDraftState,
        'slug' | 'documentState' | 'taxonomyTermIds'
      >;
    }
  | { type: 'fieldsChanged'; value: Record<string, unknown> }
  | {
      /**
       * Translated fields that took a while to arrive. A field that changed
       * since `since` was edited meanwhile and keeps the edit.
       */
      type: 'translationArrived';
      since: Record<string, unknown>;
      value: Record<string, unknown>;
    }
  | { type: 'fieldChanged'; fieldKey: string; value: unknown }
  | { type: 'slugChanged'; value: string }
  | {
      type: 'taxonomyTermsMerged';
      value: Record<string, string[]>;
    }
  | { type: 'taxonomyChanged'; taxonomyKey: string; termIds: string[] }
  | { type: 'scheduleChanged'; value: string }
  | { type: 'detailsChanged'; value: VersionDetailChanges }
  | {
      type: 'existingDraftSaved';
      baseVersionId: string | null;
      /** What was saved; edits made while it saved stay unsaved. */
      saved: ContentEditorDraftState;
    }
  | { type: 'draftMarkedClean' };

const NO_DETAIL_CHANGES: VersionDetailChanges = {};

const INITIAL_CONTENT_EDITOR_DRAFT: ContentEditorDraftState = {
  slug: '',
  documentState: {},
  taxonomyTermIds: {},
  scheduledAt: '',
  baseVersionId: null,
  detailChanges: NO_DETAIL_CHANGES,
  isDirty: false,
  isScheduleDirty: false,
};

function contentEditorDraftReducer(
  state: ContentEditorDraftState,
  action: ContentEditorDraftAction,
): ContentEditorDraftState {
  switch (action.type) {
    case 'hydrated':
      return {
        ...action.value,
        detailChanges: NO_DETAIL_CHANGES,
        isDirty: false,
        isScheduleDirty: false,
      };
    case 'defaultsApplied':
      // Schema defaults for a new entry. Values already in the draft win, and
      // prefilled defaults alone do not make the draft dirty.
      return {
        ...state,
        documentState: { ...action.value, ...state.documentState },
      };
    case 'seeded':
      // Unsaved until the person saves, so leaving asks first.
      return { ...state, ...action.value, isDirty: true };
    case 'fieldsChanged':
      return {
        ...state,
        documentState: { ...state.documentState, ...action.value },
        isDirty: true,
      };
    case 'translationArrived': {
      const unedited = Object.entries(action.value).filter(
        ([key]) => state.documentState[key] === action.since[key],
      );
      if (unedited.length === 0) return state;
      return {
        ...state,
        documentState: {
          ...state.documentState,
          ...Object.fromEntries(unedited),
        },
        isDirty: true,
      };
    }
    case 'fieldChanged':
      return {
        ...state,
        documentState: {
          ...state.documentState,
          [action.fieldKey]: action.value,
        },
        isDirty: true,
      };
    case 'slugChanged':
      return { ...state, slug: action.value, isDirty: true };
    case 'taxonomyTermsMerged':
      return {
        ...state,
        taxonomyTermIds: { ...state.taxonomyTermIds, ...action.value },
        isDirty: true,
      };
    case 'taxonomyChanged':
      return {
        ...state,
        taxonomyTermIds: {
          ...state.taxonomyTermIds,
          [action.taxonomyKey]: action.termIds,
        },
        isDirty: true,
      };
    case 'scheduleChanged':
      return { ...state, scheduledAt: action.value, isScheduleDirty: true };
    case 'detailsChanged':
      return {
        ...state,
        detailChanges: { ...state.detailChanges, ...action.value },
        isDirty: true,
      };
    case 'existingDraftSaved':
      return {
        ...state,
        baseVersionId: action.baseVersionId,
        detailChanges:
          state.detailChanges === action.saved.detailChanges
            ? NO_DETAIL_CHANGES
            : state.detailChanges,
        isDirty:
          state.slug !== action.saved.slug ||
          state.documentState !== action.saved.documentState ||
          state.detailChanges !== action.saved.detailChanges ||
          state.taxonomyTermIds !== action.saved.taxonomyTermIds,
      };
    case 'draftMarkedClean':
      return { ...state, isDirty: false };
  }
}

export function useContentEditorDraft(detail: ContentEntryDetail | undefined) {
  const [draftState, dispatchDraft] = useReducer(
    contentEditorDraftReducer,
    INITIAL_CONTENT_EDITOR_DRAFT,
  );
  // The entry and draft version last loaded into the editor.
  const loaded = useRef<{ entryId: string; version: number } | null>(null);
  const hydrateEditorSnapshot = useCallback(
    (nextDetail: ContentEntryDetail) => {
      loaded.current = {
        entryId: nextDetail.entry.id,
        version: nextDetail.draft_version?.version_number ?? 0,
      };

      const nextAssignments: Record<string, string[]> = {};
      Object.entries(nextDetail.draft_taxonomies || {}).forEach(
        ([taxonomyKey, terms]) => {
          nextAssignments[taxonomyKey] = terms.map((term) => term.id);
        },
      );
      dispatchDraft({
        type: 'hydrated',
        value: {
          baseVersionId: nextDetail.draft_version?.id ?? null,
          slug: nextDetail.entry.slug || '',
          documentState: (nextDetail.draft_version?.document || {}) as Record<
            string,
            unknown
          >,
          taxonomyTermIds: nextAssignments,
          scheduledAt: toScheduleInstant(nextDetail.entry.scheduled_at),
        },
      });
    },
    [],
  );

  // Read when a new detail arrives, without re-running for every edit.
  const latestDraft = useRef(draftState);
  useEffect(() => {
    latestDraft.current = draftState;
  }, [draftState]);

  useEffect(() => {
    if (!detail) return;
    if (loaded.current?.entryId !== detail.entry.id) {
      hydrateEditorSnapshot(detail);
      return;
    }
    // A newer draft saved elsewhere replaces this one, unless it has edits;
    // saving those then reports the conflict.
    const draft = latestDraft.current;
    const version = detail.draft_version;
    const isNewer =
      version != null &&
      version.id !== draft.baseVersionId &&
      version.version_number > loaded.current.version;
    if (isNewer && !draft.isDirty && !draft.isScheduleDirty) {
      hydrateEditorSnapshot(detail);
    }
  }, [detail, hydrateEditorSnapshot]);

  return { draftState, dispatchDraft, hydrateEditorSnapshot };
}
