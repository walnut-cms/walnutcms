import {
  Archive,
  ArrowsClockwise,
  LockSimple,
  Sparkle,
  Translate,
  Warning,
} from '@phosphor-icons/react';

import {
  type CSSProperties,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate, useParams, useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { AIAssistButton } from '@/components/editor/AIAssistButton';
import { AIFieldPanel } from '@/components/editor/AIFieldPanel';
import {
  ContentFieldEditor,
  preloadRichText,
} from '@/components/editor/ContentFieldEditor';
import { CoverImageField } from '@/components/editor/CoverImageField';
import {
  AIMetadataDialog,
  TranslateReviewDialog,
} from '@/components/editor/dialogs';
import { fieldDefaults, normalizeSchema } from '@/components/editor/document';
import { EditorActionBar } from '@/components/editor/EditorActionBar';
import { EditorBanner } from '@/components/editor/EditorBanner';
import {
  EntrySettingsPanel,
  type SeoSettings,
} from '@/components/editor/EntrySettingsPanel';
import {
  type AddTranslationMode,
  LocaleSwitcher,
} from '@/components/editor/LocaleSwitcher';
import { PreviewButton } from '@/components/editor/PreviewButton';
import {
  entryHeadDocument,
  entryHeadTermIds,
  localeName,
  translationSource,
} from '@/components/editor/translation';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Label } from '@/components/ui/label';
import { BackLink } from '@/components/ui/page';
import { Skeleton } from '@/components/ui/skeleton';
import { Textarea } from '@/components/ui/textarea';
import { useAuth } from '@/contexts/AuthContext';
import { useAIAvailability } from '@/hooks/useAIAvailability';
import { failureFieldKey, useAITranslation } from '@/hooks/useAITranslation';
import { useAsset } from '@/hooks/useAssets';
import { useCompactLayout } from '@/hooks/useCompactLayout';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useContentEntry, useContentType } from '@/hooks/useContent';
import { useContentEditorActions } from '@/hooks/useContentEditorActions';
import { useContentEditorAI } from '@/hooks/useContentEditorAI';
import { useContentEditorDraft } from '@/hooks/useContentEditorDraft';
import { useCreateTranslation, useSiteLocales } from '@/hooks/useLocalization';
import { useFlagPreference } from '@/hooks/usePreference';
import { useSiteStore } from '@/hooks/useSites';
import { useStableCallback } from '@/hooks/useStableCallback';
import { useStickyOffset } from '@/hooks/useStickyOffset';
import { useUnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard';
import { useWorkflows } from '@/hooks/useWorkflows';
import {
  type AuthorOption,
  type ContentField,
  type WorkflowTransition,
} from '@/lib/api';
import { formatLongDateTime } from '@/lib/format';
import { formatReadingStats } from '@/lib/readingStats';
import { scheduleTimeZoneLabel } from '@/lib/scheduleTime';
import { isModKey } from '@/lib/shortcuts';
import { cn, errorMessage } from '@/lib/utils';

const TITLE_MAX_LENGTH = 200;
/** The title's count appears once it is this close to the limit. */
const TITLE_COUNTER_FROM = 160;
/** Guidance for the summary's length when its field sets no maximum. */
const SUMMARY_LIMIT = 300;
/** Field types the canvas can show as plain text under the title. */
const TEXT_FIELD_TYPES = new Set(['text', 'textarea']);

/** The title and summary are borderless text set on the page. */
const CANVAS_TEXT_CLASS =
  'min-h-0 resize-none rounded-none border-0 bg-transparent dark:bg-transparent px-0 py-0 shadow-none placeholder:text-muted-foreground focus-visible:border-0 focus-visible:ring-0 disabled:cursor-default disabled:bg-transparent';
/** The AI button beside canvas text shows on hover and keyboard focus. */
const CANVAS_AI_BUTTON_CLASS =
  'mt-1 opacity-0 transition-opacity group-focus-within/title:opacity-100 group-hover/title:opacity-100 pointer-coarse:opacity-100';

/**
 * The article's measure: wide enough to use a large screen, narrow enough
 * that lines stay readable. The docked toolbar lines up with it.
 */
const ARTICLE_WIDTH_CLASS = 'mx-auto w-full max-w-[960px]';
/** Side padding of the writing column, shared by the toolbar and article. */
const COLUMN_GUTTER_CLASS = 'px-4 sm:px-8 lg:px-16';

const SETTINGS_PANEL_KEY = 'walnut:editor-settings-open';

const NO_TRANSITIONS: WorkflowTransition[] = [];

/**
 * Every entry is its own editor session, as is every new translation, so the
 * draft, undo history and open panels of one never carry over to the next.
 * Changing the language of a new entry keeps its session and its text.
 */
export function ContentEditor() {
  const { typeKey = '', entryId = '' } = useParams();
  const [searchParams] = useSearchParams();
  const translationOf = searchParams.get('translationOf') ?? '';
  const locale = translationOf ? (searchParams.get('locale') ?? '') : '';
  return (
    <ContentEditorSession
      key={[typeKey, entryId || 'new', translationOf, locale].join('/')}
    />
  );
}

// Typing in the body changes the draft on every keystroke, which re-renders
// this component. The action bar, cover image and settings panel are memoized
// and get stable callbacks, so that typing does not re-render them too.
function ContentEditorSession() {
  // Also loads the text of the AI panels and the media picker, so opening one
  // later never swaps the editor for a loading screen.
  const { t } = useTranslation(['content', 'common', 'ai', 'assets']);
  const { typeKey = '', entryId = '' } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const siteId = useSiteStore();
  const isEditing = Boolean(entryId);
  const contentTypeQuery = useContentType(siteId, typeKey);
  const contentType = contentTypeQuery.data;
  const entryQuery = useContentEntry(siteId, typeKey, entryId, {
    enabled: isEditing,
  });
  const detail = entryQuery.data;
  const entryType = detail?.content_type ?? contentType;
  const isSingle = Boolean(entryType?.is_single);
  // A single's list opens its entry, so leaving goes to the dashboard.
  const backTo = isSingle ? '/' : `/content/${typeKey}`;
  const backLabel = isSingle
    ? t('common:nav.dashboard')
    : contentType?.name || t('editor.entry');
  const { data: workflows = [] } = useWorkflows(siteId);
  const currentWorkflow = workflows.find(
    (workflow) =>
      workflow.key ===
      (contentType?.workflow?.key || detail?.content_type.workflow?.key),
  );
  const aiAvailable = useAIAvailability(siteId);
  const localesQuery = useSiteLocales(siteId);
  const locales = useMemo(() => localesQuery.data ?? [], [localesQuery.data]);
  const localized = Boolean(entryType?.is_localized);
  // The language controls appear once the site has a second language.
  const showLanguages = localized && locales.length > 1;
  const defaultLocale = locales.find((locale) => locale.is_default)?.code ?? '';
  // A new translation started with AI translates this entry.
  const translationOf = isEditing
    ? ''
    : (searchParams.get('translationOf') ?? '');
  const requestedLocale = searchParams.get('locale') ?? '';
  const newEntryLocale =
    !isEditing && localized
      ? locales.some((locale) => locale.code === requestedLocale)
        ? requestedLocale
        : defaultLocale
      : '';
  const currentLocale = isEditing
    ? (detail?.entry.locale ?? defaultLocale)
    : newEntryLocale;
  const translations = detail?.translations ?? [];
  const [bodyWords, setBodyWords] = useState(0);
  // The body's toolbar is docked at the top of the writing column. It only
  // formats the body, so it is disabled while the title or summary has focus.
  const [toolbarSlot, setToolbarSlot] = useState<HTMLFieldSetElement | null>(
    null,
  );
  const [isWritingIntro, setIsWritingIntro] = useState(false);
  const compact = useCompactLayout();
  const [sheetOpen, setSheetOpen] = useState(false);
  useEffect(() => {
    if (!compact) setSheetOpen(false);
  }, [compact]);
  const [settingsOpen, setSettingsOpen] = useFlagPreference(
    SETTINGS_PANEL_KEY,
    true,
  );
  const toggleSettings = useStableCallback(() =>
    setSettingsOpen(!settingsOpen),
  );
  const openSheet = useStableCallback(() => setSheetOpen(true));

  const taxonomyBindings = useMemo(
    () => detail?.taxonomy_bindings || contentType?.taxonomies || [],
    [detail?.taxonomy_bindings, contentType?.taxonomies],
  );

  const { draftState, dispatchDraft, hydrateEditorSnapshot } =
    useContentEditorDraft(detail);

  // A new AI translation opens filled with the source entry's newest version,
  // then its translated fields replace the text as they arrive. It stays
  // unsaved until the editor saves it.
  const sourceQuery = useContentEntry(siteId, typeKey, translationOf, {
    enabled: Boolean(translationOf),
  });
  const sourceDetail = sourceQuery.data;
  const sourceLocale = sourceDetail?.entry.locale ?? '';
  // The server gives a new entry this author too: the person writing it, or
  // for a translation whoever the original is by.
  const { user } = useAuth();
  const defaultAuthor = useMemo<AuthorOption | null>(() => {
    if (translationOf) return sourceDetail?.author ?? null;
    return user && { id: user.id, name: user.name };
  }, [translationOf, sourceDetail?.author, user]);
  const seedTranslation = useAITranslation({
    siteId,
    typeKey,
    sourceLocale,
    targetLocale: newEntryLocale,
  });
  const seedDocument = useRef<Record<string, unknown> | null>(null);
  const translateSeed = seedTranslation.translate;
  // `since` is the draft the translation started from: a field edited while
  // it ran keeps the edit.
  const runSeedTranslation = useCallback(
    async (since: Record<string, unknown>, fieldKeys?: string[]) => {
      if (!seedDocument.current) return;
      const result = await translateSeed(seedDocument.current, fieldKeys);
      if (result) {
        dispatchDraft({
          type: 'translationArrived',
          since,
          value: result.fields,
        });
      }
    },
    [translateSeed, dispatchDraft],
  );
  useEffect(() => {
    if (!sourceDetail || !newEntryLocale || seedDocument.current) return;
    const document = entryHeadDocument(sourceDetail);
    const documentState = structuredClone(document);
    seedDocument.current = document;
    dispatchDraft({
      type: 'seeded',
      value: {
        slug: '',
        documentState,
        taxonomyTermIds: entryHeadTermIds(sourceDetail),
      },
    });
    void runSeedTranslation(documentState);
  }, [sourceDetail, newEntryLocale, dispatchDraft, runSeedTranslation]);
  const {
    slug,
    documentState,
    taxonomyTermIds,
    scheduledAt,
    isDirty,
    isScheduleDirty,
  } = draftState;
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const { requestLeave, dialog: unsavedChangesDialog } = useUnsavedChangesGuard(
    {
      isDirty: isDirty || isScheduleDirty,
      message: t('editor.leaveWarning'),
    },
  );

  const schema = useMemo(
    () =>
      normalizeSchema(
        detail?.content_type.schema || contentType?.schema || { fields: [] },
      ),
    [contentType?.schema, detail?.content_type.schema],
  );
  useEffect(() => preloadRichText(schema.fields), [schema.fields]);

  // A new entry starts with the schema's default values, applied once when
  // the content type has loaded.
  const defaultsApplied = useRef(false);
  useEffect(() => {
    if (isEditing || defaultsApplied.current || schema.fields.length === 0) {
      return;
    }
    defaultsApplied.current = true;
    const defaults = fieldDefaults(schema.fields);
    if (Object.keys(defaults).length > 0) {
      dispatchDraft({ type: 'defaultsApplied', value: defaults });
    }
  }, [isEditing, schema.fields, dispatchDraft]);

  const titleField = useMemo(
    () => schema.fields.find((f) => f.key === 'title' || f.key === 'name'),
    [schema.fields],
  );

  const featuredImageField = useMemo(
    () =>
      schema.fields.find((f) => f.type === 'media' && f.key.includes('image')),
    [schema.fields],
  );

  const excerptField = useMemo(
    () => schema.fields.find((f) => f.key === 'excerpt'),
    [schema.fields],
  );

  const contentField = useMemo(
    () =>
      schema.fields.find((f) => f.type === 'rich_text' || f.key === 'content'),
    [schema.fields],
  );
  // A rich text body is written straight onto the page under the title, with
  // no field label or frame, so the editor reads as a document, not a form.
  const bodyField =
    contentField?.type === 'rich_text' ? contentField : undefined;

  const metaDescField = useMemo(
    () => schema.fields.find((f) => f.key === 'meta_description'),
    [schema.fields],
  );
  // Plain text summaries sit under the title and plain text descriptions in
  // the search preview; any other field type keeps its labelled field.
  const summaryField =
    excerptField && TEXT_FIELD_TYPES.has(excerptField.type)
      ? excerptField
      : undefined;
  const seoField =
    metaDescField && TEXT_FIELD_TYPES.has(metaDescField.type)
      ? metaDescField
      : undefined;
  const remainingFields = useMemo(
    () =>
      schema.fields.filter(
        (f) =>
          f !== titleField &&
          f !== featuredImageField &&
          f !== excerptField &&
          f !== contentField &&
          f !== metaDescField,
      ),
    [
      schema.fields,
      titleField,
      featuredImageField,
      excerptField,
      contentField,
      metaDescField,
    ],
  );

  const labelledFields = [
    bodyField ? undefined : contentField,
    summaryField ? undefined : excerptField,
    seoField ? undefined : metaDescField,
    ...remainingFields,
  ].filter((field): field is ContentField => Boolean(field));
  const textValue = (fieldKey: string) => {
    const value = documentState[fieldKey];
    return typeof value === 'string' ? value : '';
  };

  const handleFieldChange = useCallback(
    (fieldKey: string, value: unknown) => {
      dispatchDraft({ type: 'fieldChanged', fieldKey, value });
    },
    [dispatchDraft],
  );

  const {
    aiMetadataOpen,
    setAIMetadataOpen,
    aiInlineFieldKey,
    aiInlineDefaultOp,
    openAIInline,
    closeAIInline,
    handleAIInlineApply,
    handleAIMetadataApplyFields,
    handleAIMetadataApplyTaxonomies,
    handleAIApplyOutline,
    handleAIApplyDraft,
  } = useContentEditorAI({
    contentFieldKey: contentField?.key,
    onFieldChange: handleFieldChange,
    onSlugChange: (value) => {
      dispatchDraft({ type: 'slugChanged', value });
    },
    onMergeTaxonomyTermIds: (termIds) => {
      dispatchDraft({ type: 'taxonomyTermsMerged', value: termIds });
    },
  });

  const bodyFieldKey = bodyField?.key;
  const openBodyAI = useCallback(() => {
    if (bodyFieldKey) openAIInline(bodyFieldKey);
  }, [bodyFieldKey, openAIInline]);

  const renderAIFieldPanel = (field: ContentField) =>
    aiAvailable &&
    aiInlineFieldKey === field.key && (
      <AIFieldPanel
        siteId={siteId}
        typeKey={typeKey}
        entryId={entryId}
        fieldKey={field.key}
        fieldLabel={field.label}
        fieldType={field.type}
        documentState={documentState}
        taxonomyTermIds={taxonomyTermIds}
        defaultOperation={aiInlineDefaultOp}
        onApply={(text) => handleAIInlineApply(field.key, field.type, text)}
        onClose={closeAIInline}
      />
    );

  const {
    handleSave,
    handleTransition,
    handleRestoreVersion,
    handleArchive,
    handleDelete,
    conflictDialogOpen,
    setConflictDialogOpen,
  } = useContentEditorActions({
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
  });

  const createTranslation = useCreateTranslation();
  const [retranslateOpen, setRetranslateOpen] = useState(false);
  const source = useMemo(
    () => translationSource(translations, locales, entryId),
    [translations, locales, entryId],
  );
  const otherTranslations = useMemo(
    () =>
      translations.filter(
        (translation) =>
          translation.entry_id !== entryId && !translation.is_archived,
      ),
    [translations, entryId],
  );
  const openTranslation = useStableCallback((id: string) =>
    requestLeave(() => navigate(`/content/${typeKey}/${id}`)),
  );
  const addTranslation = useStableCallback(
    (locale: string, mode: AddTranslationMode) => {
      if (!source) return;
      if (mode === 'ai') {
        requestLeave(() =>
          navigate(
            `/content/${typeKey}/new?translationOf=${source.entry_id}&locale=${encodeURIComponent(locale)}`,
          ),
        );
        return;
      }
      requestLeave(() =>
        createTranslation.mutate(
          { siteId, typeKey, entryId: source.entry_id, locale },
          {
            onSuccess: (created) => {
              toast.success(t('locales.created'));
              navigate(`/content/${typeKey}/${created.entry.id}`);
            },
            onError: (error) =>
              toast.error(errorMessage(error, t('locales.createFailed'))),
          },
        ),
      );
    },
  );
  const chooseNewLocale = useStableCallback((locale: string) =>
    setSearchParams(
      (current) => {
        const params = new URLSearchParams(current);
        params.set('locale', locale);
        return params;
      },
      { replace: true },
    ),
  );
  const openRetranslate = useCallback(() => setRetranslateOpen(true), []);
  const applyTranslatedFields = useCallback(
    (values: Record<string, unknown>) =>
      dispatchDraft({ type: 'fieldsChanged', value: values }),
    [dispatchDraft],
  );

  const currentStage = detail?.entry.current_stage_key || 'draft';
  const isArchived = Boolean(detail?.entry.is_archived);
  const availableTransitions = useMemo(
    () =>
      isEditing && !isArchived && currentWorkflow
        ? currentWorkflow.transitions.filter(
            (transition) => transition.from_stage_key === currentStage,
          )
        : NO_TRANSITIONS,
    [isEditing, isArchived, currentWorkflow, currentStage],
  );
  const isReadOnly =
    isArchived || currentStage === 'published' || currentStage === 'scheduled';
  const titleLength = titleField ? textValue(titleField.key).length : 0;
  const summaryLimit = summaryField?.max_length ?? SUMMARY_LIMIT;
  const summaryLength = summaryField ? textValue(summaryField.key).length : 0;
  const readOnlyReason = isArchived
    ? t('editor.readOnlyArchived')
    : currentStage === 'published'
      ? t('editor.readOnlyPublished')
      : currentStage === 'scheduled'
        ? detail?.entry.scheduled_at
          ? t('editor.readOnlyScheduledAt', {
              date: formatLongDateTime(detail.entry.scheduled_at),
            })
          : t('editor.readOnlyScheduled')
        : null;
  const selectedFeaturedAssetId = featuredImageField
    ? String(documentState[featuredImageField.key] || '')
    : '';
  const { data: selectedFeaturedAsset } = useAsset(
    siteId,
    selectedFeaturedAssetId,
    { enabled: Boolean(selectedFeaturedAssetId) },
  );
  const hasUnsavedChanges = isDirty || isScheduleDirty;
  const { ref: headerRef, offset: headerOffset } =
    useStickyOffset<HTMLDivElement>();

  // Mod+S saves the draft, matching the Save draft button. The stable handler
  // keeps the listener subscribed once while always saving the latest draft.
  const saveDraft = useStableCallback(handleSave);
  useEffect(() => {
    if (isReadOnly) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (
        isModKey(event) &&
        !event.shiftKey &&
        !event.altKey &&
        event.key.toLowerCase() === 's'
      ) {
        event.preventDefault();
        if (!event.repeat) void saveDraft();
      }
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [isReadOnly, saveDraft]);

  // Typing changes the draft on every keystroke; these stay stable so the
  // memoized action bar and settings panel do not re-render with it.
  const restoreVersion = useStableCallback(handleRestoreVersion);
  const savedTitle = detail?.entry.display_title || t('common:untitled');
  const archiveEntry = useStableCallback(() => void handleArchive(savedTitle));
  const deleteEntry = useStableCallback(() => void handleDelete(savedTitle));
  const runTransition = useStableCallback((transition: WorkflowTransition) =>
    handleTransition(transition.key, Boolean(transition.requires_schedule)),
  );
  const leave = useStableCallback(() => requestLeave(() => navigate(backTo)));
  const openAIMetadata = useCallback(
    () => setAIMetadataOpen(true),
    [setAIMetadataOpen],
  );
  const featuredImageKey = featuredImageField?.key;
  const changeCoverImage = useCallback(
    (nextValue: string) => {
      if (featuredImageKey) handleFieldChange(featuredImageKey, nextValue);
    },
    [featuredImageKey, handleFieldChange],
  );
  const saveBeforePreview = useStableCallback(async () =>
    isDirty ? handleSave() : true,
  );
  const preview = useMemo(
    () =>
      isEditing && !isArchived ? (
        <PreviewButton
          siteId={siteId}
          typeKey={typeKey}
          entryId={entryId}
          availability={detail?.preview}
          saveFirst={saveBeforePreview}
        />
      ) : undefined,
    [
      isEditing,
      isArchived,
      siteId,
      typeKey,
      entryId,
      detail?.preview,
      saveBeforePreview,
    ],
  );
  const localeSwitcher = useMemo(
    () =>
      showLanguages && currentLocale ? (
        <LocaleSwitcher
          locales={locales}
          currentLocale={currentLocale}
          translations={translations}
          sourceLocale={source?.locale}
          onChooseNewLocale={
            !isEditing && !translationOf ? chooseNewLocale : undefined
          }
          onOpenTranslation={isEditing ? openTranslation : undefined}
          onAddTranslation={isEditing ? addTranslation : undefined}
          onRetranslate={
            isEditing && !isReadOnly && otherTranslations.length > 0
              ? openRetranslate
              : undefined
          }
          aiAvailable={aiAvailable}
          disabled={
            (!isEditing && Boolean(translationOf)) ||
            createTranslation.isPending
          }
        />
      ) : undefined,
    [
      showLanguages,
      currentLocale,
      locales,
      translations,
      source?.locale,
      isEditing,
      translationOf,
      chooseNewLocale,
      openTranslation,
      addTranslation,
      isReadOnly,
      otherTranslations.length,
      openRetranslate,
      aiAvailable,
      createTranslation.isPending,
    ],
  );
  const sharedFieldLabels = showLanguages
    ? schema.fields.filter((field) => field.shared).map((field) => field.label)
    : [];
  const seedFailures = new Map<string, string[]>();
  for (const failure of seedTranslation.failed) {
    const key = failureFieldKey(failure.path);
    seedFailures.set(key, [
      ...(seedFailures.get(key) ?? []),
      t(`translate.reasons.${failure.reason}`),
    ]);
  }
  const sourceName = localeName(locales, sourceLocale);

  const timeZoneLabel = useMemo(
    () => scheduleTimeZoneLabel(scheduledAt),
    [scheduledAt],
  );
  const canSchedule = availableTransitions.some(
    (transition) => transition.requires_schedule,
  );

  const entryTitle = titleField
    ? textValue(titleField.key)
    : detail?.entry.display_title || '';
  const seoDescription = seoField ? textValue(seoField.key) : '';
  const summaryText = summaryField ? textValue(summaryField.key) : undefined;
  const seoAIPanel = seoField ? renderAIFieldPanel(seoField) : null;
  const seo = useMemo<SeoSettings | undefined>(
    () =>
      seoField && {
        field: seoField,
        description: seoDescription,
        fallbackDescription: summaryText,
        title: entryTitle,
        imageUrl: selectedFeaturedAsset?.url,
        aiPanel: seoAIPanel,
      },
    [
      seoField,
      seoDescription,
      summaryText,
      entryTitle,
      selectedFeaturedAsset?.url,
      seoAIPanel,
    ],
  );

  // What the editor cannot open without. A new entry waits for the site's
  // languages and the entry it translates, or it would be saved in the wrong
  // language or without its source's text.
  const requiredQueries = [
    contentTypeQuery,
    ...(isEditing ? [entryQuery] : []),
    ...(!isEditing && localized ? [localesQuery] : []),
    ...(translationOf ? [sourceQuery] : []),
  ];
  const failedQueries = requiredQueries.filter(
    (query) => query.isError && !query.data,
  );
  if (failedQueries.length > 0) {
    return (
      <div className="space-y-4 p-4 sm:p-6 lg:p-8">
        <BackLink to={backTo}>{backLabel}</BackLink>
        <EmptyState>
          <EmptyStateTitle>{t('editor.loadFailed')}</EmptyStateTitle>
          <EmptyStateDescription>
            {errorMessage(failedQueries[0].error, t('editor.loadFailed'))}
          </EmptyStateDescription>
          <Button
            variant="outline"
            className="mt-4"
            onClick={() => {
              for (const query of failedQueries) void query.refetch();
            }}
          >
            <ArrowsClockwise aria-hidden="true" />
            {t('common:actions.retry')}
          </Button>
        </EmptyState>
      </div>
    );
  }

  if (requiredQueries.some((query) => query.isLoading)) {
    return (
      <div className="space-y-4 p-4 sm:p-6 lg:p-8">
        <Skeleton className="h-10 w-40" />
        <Skeleton className="h-12 w-full" />
        <Skeleton className="h-96 w-full rounded-xl" />
      </div>
    );
  }

  const settingsPanel = (
    <EntrySettingsPanel
      siteId={siteId}
      typeKey={typeKey}
      entryId={entryId}
      detail={detail}
      schema={schema}
      taxonomyBindings={taxonomyBindings}
      workflowName={currentWorkflow?.name}
      stageKey={currentStage}
      canSchedule={canSchedule}
      scheduledAt={scheduledAt}
      timeZoneLabel={timeZoneLabel}
      slug={slug}
      isSingle={isSingle}
      bylinesEnabled={Boolean(entryType?.bylines_enabled)}
      defaultAuthor={defaultAuthor}
      detailChanges={draftState.detailChanges}
      hasTitleField={Boolean(titleField)}
      taxonomyTermIds={taxonomyTermIds}
      readOnly={isReadOnly}
      dispatchDraft={dispatchDraft}
      onFieldChange={handleFieldChange}
      onOpenAI={aiAvailable ? openAIInline : undefined}
      onRestoreVersion={restoreVersion}
      onArchive={archiveEntry}
      onDelete={deleteEntry}
      seo={seo}
    />
  );
  return (
    // Fills the workspace panel: 1rem of shell padding and its 2px of border
    // come off the viewport height on desktop.
    <div
      className="page-enter flex min-h-dvh flex-col lg:min-h-[calc(100vh-1rem-2px)]"
      style={{ '--editor-sticky-top': `${headerOffset}px` } as CSSProperties}
    >
      <EditorActionBar
        ref={headerRef}
        backTo={backTo}
        backLabel={backLabel}
        onBack={leave}
        title={
          isEditing
            ? savedTitle
            : (isSingle && contentType?.name) || t('editor.new')
        }
        stageKey={currentStage}
        isDirty={isDirty}
        hasUnsavedChanges={hasUnsavedChanges}
        savedAt={isEditing ? detail?.entry.updated_at : undefined}
        readOnly={isReadOnly}
        onAIAssist={aiAvailable ? openAIMetadata : undefined}
        onSave={saveDraft}
        transitions={availableTransitions}
        onTransition={runTransition}
        settingsOpen={compact ? sheetOpen : settingsOpen}
        onToggleSettings={compact ? openSheet : toggleSettings}
        localeSwitcher={localeSwitcher}
        preview={preview}
      />

      {readOnlyReason && (
        <EditorBanner icon={isArchived ? Archive : LockSimple}>
          {readOnlyReason}
        </EditorBanner>
      )}
      {showLanguages && detail?.shared_fields_stale && (
        <EditorBanner icon={Warning} tone="warning">
          {t('translations.staleNotice')}
        </EditorBanner>
      )}
      {translationOf && seedTranslation.status === 'translating' && (
        <EditorBanner icon={Sparkle}>
          {t('translate.seeding', { source: sourceName })}
        </EditorBanner>
      )}
      {translationOf && seedTranslation.status === 'error' && (
        <EditorBanner
          icon={Warning}
          tone="warning"
          actions={
            <Button
              variant="ghost"
              size="sm"
              onClick={() => void runSeedTranslation(documentState)}
            >
              <ArrowsClockwise aria-hidden="true" />
              {t('common:actions.retry')}
            </Button>
          }
        >
          {t('translate.seedFailed', { source: sourceName })}
        </EditorBanner>
      )}
      {translationOf && seedFailures.size > 0 && (
        <EditorBanner icon={Warning} tone="warning">
          <p>{t('translate.failedFields', { source: sourceName })}</p>
          <ul className="mt-1.5 space-y-1">
            {[...seedFailures].map(([fieldKey, reasons]) => (
              <li key={fieldKey} className="flex flex-wrap items-center gap-2">
                <span className="font-medium">
                  {schema.fields.find((field) => field.key === fieldKey)
                    ?.label ?? fieldKey}
                </span>
                <span>{reasons.join(' ')}</span>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-7"
                  disabled={seedTranslation.status === 'translating'}
                  onClick={() =>
                    void runSeedTranslation(documentState, [fieldKey])
                  }
                >
                  <ArrowsClockwise aria-hidden="true" />
                  {t('common:actions.retry')}
                </Button>
              </li>
            ))}
          </ul>
        </EditorBanner>
      )}
      {sharedFieldLabels.length > 0 && (
        <EditorBanner icon={Translate}>
          {t('translations.sharedFields', {
            fields: sharedFieldLabels.join(', '),
          })}
        </EditorBanner>
      )}

      {/* The writing column carries the divider so it runs the panel's full
          height however short the settings are. The article is centred in it
          at a reading measure, with the body's toolbar docked above. */}
      <div
        className={cn(
          'flex-1 lg:grid',
          settingsOpen
            ? 'lg:grid-cols-[minmax(0,1fr)_320px]'
            : 'lg:grid-cols-[minmax(0,1fr)]',
        )}
      >
        <div
          className={cn(
            'min-w-0',
            settingsOpen && 'lg:border-r lg:border-border',
          )}
        >
          <div className={cn(COLUMN_GUTTER_CLASS, 'py-6 sm:py-8 lg:py-10')}>
            <article className={ARTICLE_WIDTH_CLASS}>
              {featuredImageField && (
                <div className={selectedFeaturedAssetId ? 'mb-9' : 'mb-3'}>
                  <CoverImageField
                    siteId={siteId}
                    label={featuredImageField.label}
                    selectedAssetId={selectedFeaturedAssetId}
                    selectedAsset={selectedFeaturedAsset}
                    onChange={changeCoverImage}
                    disabled={isReadOnly}
                  />
                </div>
              )}

              {/* Focus here disables the docked toolbar, which formats only
                the body. */}
              <div
                onFocus={() => setIsWritingIntro(true)}
                onBlur={(event) => {
                  if (!event.currentTarget.contains(event.relatedTarget)) {
                    setIsWritingIntro(false);
                  }
                }}
              >
                {titleField && (
                  <div className="group/title">
                    <div className="flex items-start gap-2">
                      <Textarea
                        id={titleField.key}
                        aria-label={titleField.label}
                        placeholder={
                          titleField.label === 'Title'
                            ? t('common:untitled')
                            : t('editor.fieldPlaceholder', {
                                label: titleField.label,
                              })
                        }
                        value={textValue(titleField.key)}
                        maxLength={TITLE_MAX_LENGTH}
                        rows={1}
                        disabled={isReadOnly}
                        onKeyDown={(event) => {
                          // Titles are single-line; Enter must not insert a break.
                          if (event.key === 'Enter') event.preventDefault();
                        }}
                        onChange={(event) =>
                          handleFieldChange(
                            titleField.key,
                            event.target.value.replace(/[\r\n]+/g, ' '),
                          )
                        }
                        className={cn(
                          CANVAS_TEXT_CLASS,
                          'editor-title font-display disabled:text-foreground',
                        )}
                      />
                      {aiAvailable && !isReadOnly && (
                        <AIAssistButton
                          label={t('editor.aiTitles')}
                          onClick={() =>
                            openAIInline(titleField.key, 'title_suggestions')
                          }
                          className={CANVAS_AI_BUTTON_CLASS}
                        />
                      )}
                    </div>
                    {renderAIFieldPanel(titleField)}
                    {/* Only worth showing near the limit. */}
                    {titleLength >= TITLE_COUNTER_FROM && (
                      <p className="mt-1 text-right text-xs text-muted-foreground tabular-nums">
                        {titleLength}/{TITLE_MAX_LENGTH}
                      </p>
                    )}
                  </div>
                )}

                {summaryField && (
                  <div className="group/title mt-3">
                    <div className="flex items-start gap-2">
                      <Textarea
                        aria-label={summaryField.label}
                        placeholder={t('editor.summaryPlaceholder')}
                        value={textValue(summaryField.key)}
                        maxLength={summaryField.max_length}
                        rows={1}
                        disabled={isReadOnly}
                        onChange={(event) =>
                          handleFieldChange(
                            summaryField.key,
                            event.target.value,
                          )
                        }
                        className={cn(
                          CANVAS_TEXT_CLASS,
                          'editor-summary text-muted-foreground placeholder:text-muted-foreground/60 disabled:text-muted-foreground',
                        )}
                      />
                      {aiAvailable && !isReadOnly && (
                        <AIAssistButton
                          label={t('editor.aiAssistFor', {
                            field: summaryField.label,
                          })}
                          onClick={() => openAIInline(summaryField.key)}
                          className={CANVAS_AI_BUTTON_CLASS}
                        />
                      )}
                    </div>
                    {renderAIFieldPanel(summaryField)}
                    {summaryLength >= summaryLimit * 0.8 && (
                      <p className="mt-1 text-right text-xs text-muted-foreground tabular-nums">
                        {summaryLength}/{summaryLimit}
                      </p>
                    )}
                  </div>
                )}
              </div>

              {bodyField && (
                <>
                  {/* The body's editor renders its toolbar in here, between
                      the summary and the body. It sticks under the action bar
                      while the article scrolls. */}
                  {!isReadOnly && (
                    <fieldset
                      ref={setToolbarSlot}
                      disabled={isWritingIntro}
                      className="sticky top-[var(--editor-sticky-top,0px)] z-10 mt-6 min-h-10 min-w-0 rounded-lg bg-muted px-1.5"
                    />
                  )}
                  <div>
                    {renderAIFieldPanel(bodyField)}
                    <ContentFieldEditor
                      field={bodyField}
                      value={documentState[bodyField.key]}
                      siteId={siteId}
                      onFieldChange={handleFieldChange}
                      disabled={isReadOnly}
                      richTextVariant="canvas"
                      onAIAssist={
                        aiAvailable && !isReadOnly ? openBodyAI : undefined
                      }
                      onWordCountChange={setBodyWords}
                      toolbarContainer={toolbarSlot}
                    />
                    {bodyField.help_text && (
                      <p className="text-xs text-muted-foreground">
                        {bodyField.help_text}
                      </p>
                    )}
                  </div>
                </>
              )}

              {labelledFields.length > 0 && (
                <div
                  className={cn(
                    'space-y-8',
                    (titleField || bodyField) &&
                      'mt-12 border-t border-border pt-10',
                  )}
                >
                  {labelledFields.map((field) => {
                    const stringValue = textValue(field.key);
                    // A max length set on the field is enforced by the server;
                    // the SEO limits below are only guidance.
                    const characterLimit =
                      field.max_length ??
                      (field.key === 'meta_description'
                        ? 160
                        : field.key === 'excerpt'
                          ? 300
                          : undefined);
                    const supportsAI =
                      aiAvailable &&
                      !isReadOnly &&
                      ['text', 'textarea', 'rich_text'].includes(field.type);

                    return (
                      <div key={field.key} className="space-y-2">
                        <div className="flex items-center justify-between gap-3">
                          <div className="flex items-center gap-1.5">
                            <Label className="text-sm font-medium text-foreground">
                              {field.label}
                            </Label>
                            {field.required && (
                              <span
                                className="text-sm text-destructive"
                                aria-hidden="true"
                              >
                                *
                              </span>
                            )}
                            {showLanguages && field.shared && (
                              <Badge
                                variant="outline"
                                className="ml-1"
                                title={t('translations.sharedTooltip')}
                              >
                                <Translate aria-hidden="true" />
                                {t('translations.sharedBadge')}
                              </Badge>
                            )}
                          </div>
                          <div className="flex items-center gap-2">
                            {supportsAI && (
                              <AIAssistButton
                                label={t('editor.aiAssistFor', {
                                  field: field.label,
                                })}
                                onClick={() => openAIInline(field.key)}
                                className="size-7"
                              />
                            )}
                            {characterLimit && (
                              <span className="text-xs text-muted-foreground">
                                {stringValue.length}/{characterLimit}
                              </span>
                            )}
                          </div>
                        </div>
                        {supportsAI && renderAIFieldPanel(field)}
                        <ContentFieldEditor
                          field={field}
                          value={documentState[field.key]}
                          siteId={siteId}
                          onFieldChange={handleFieldChange}
                          disabled={isReadOnly}
                        />
                        {field.help_text && (
                          <p className="text-xs text-muted-foreground">
                            {field.help_text}
                          </p>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </article>
          </div>
          {bodyField && (
            <footer
              className={cn(
                COLUMN_GUTTER_CLASS,
                'pb-5 text-right text-xs text-muted-foreground tabular-nums',
              )}
            >
              {formatReadingStats(bodyWords)}
            </footer>
          )}
        </div>

        {compact ? (
          <Dialog open={sheetOpen} onOpenChange={setSheetOpen}>
            <DialogContent
              aria-describedby={undefined}
              className="top-auto bottom-0 max-h-[88dvh] max-w-full translate-y-0 gap-0 rounded-b-none p-0 sm:top-0 sm:right-0 sm:bottom-0 sm:left-auto sm:max-h-dvh sm:max-w-sm sm:translate-x-0 sm:rounded-none sm:p-0 sm:content-start"
            >
              <DialogTitle className="border-b border-border px-4 py-4 pr-12">
                {t('editor.entrySettings')}
              </DialogTitle>
              {settingsPanel}
            </DialogContent>
          </Dialog>
        ) : (
          <section
            aria-label={t('editor.entrySettings')}
            className={cn(
              'border-t border-border lg:sticky lg:top-[var(--editor-sticky-top,0px)] lg:max-h-[calc(100vh-var(--editor-sticky-top,0px)-1.125rem)] lg:self-start lg:overflow-y-auto lg:overscroll-contain lg:border-t-0',
              !settingsOpen && 'lg:hidden',
            )}
          >
            {settingsPanel}
          </section>
        )}
      </div>

      {aiAvailable && (
        <AIMetadataDialog
          open={aiMetadataOpen}
          onOpenChange={setAIMetadataOpen}
          siteId={siteId}
          typeKey={typeKey}
          entryId={entryId}
          documentState={documentState}
          taxonomyTermIds={taxonomyTermIds}
          titleFieldKey={titleField?.key}
          excerptFieldKey={excerptField?.key}
          metaDescFieldKey={metaDescField?.key}
          contentFieldKey={contentField?.key}
          onApplyFieldValues={handleAIMetadataApplyFields}
          onApplyTaxonomies={handleAIMetadataApplyTaxonomies}
          onApplyOutline={handleAIApplyOutline}
          onApplyDraft={handleAIApplyDraft}
          hasContentField={Boolean(contentField)}
        />
      )}
      {aiAvailable && isEditing && otherTranslations.length > 0 && (
        <TranslateReviewDialog
          open={retranslateOpen}
          onOpenChange={setRetranslateOpen}
          siteId={siteId}
          typeKey={typeKey}
          fields={schema.fields}
          locales={locales}
          targetLocale={currentLocale}
          sources={otherTranslations}
          defaultSourceEntryId={
            source && source.entry_id !== entryId
              ? source.entry_id
              : otherTranslations[0]?.entry_id
          }
          documentState={documentState}
          onApply={applyTranslatedFields}
        />
      )}
      {unsavedChangesDialog}
      {confirmDeleteDialog}
      <AlertDialog
        open={conflictDialogOpen}
        onOpenChange={setConflictDialogOpen}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('editor.conflictTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('editor.conflictDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                setConflictDialogOpen(false);
                dispatchDraft({ type: 'draftMarkedClean' });
                window.location.reload();
              }}
            >
              {t('editor.reload')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
