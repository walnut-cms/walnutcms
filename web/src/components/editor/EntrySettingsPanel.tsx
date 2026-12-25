import { Archive, Trash as Trash2 } from '@phosphor-icons/react';
import { type Dispatch, memo, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { UsageList } from '@/components/content/UsageList';
import { AIAssistButton } from '@/components/editor/AIAssistButton';
import { BylineSection } from '@/components/editor/BylineSection';
import { ContentVersionHistory } from '@/components/editor/ContentVersionHistory';
import { EditorPanelSection } from '@/components/editor/EditorPanelSection';
import { PublishSection } from '@/components/editor/PublishSection';
import { SearchPreviewSection } from '@/components/editor/SearchPreviewSection';
import { SocialCardPreview } from '@/components/editor/SocialCardPreview';
import {
  TermMultiSelect,
  TermSelect,
} from '@/components/taxonomies/TermPicker';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import type {
  ContentEditorDraftAction,
  VersionDetailChanges,
} from '@/hooks/useContentEditorDraft';
import { useUsage } from '@/hooks/useUsage';
import {
  type AuthorOption,
  bindingTaxonomyKey,
  type ContentEntryDetail,
  type ContentField,
  type ContentSchema,
  type ContentTypeTaxonomyBinding,
} from '@/lib/api';
import { toScheduleInstant } from '@/lib/scheduleTime';

/** The meta description, edited in the SEO tab beside its previews. */
export type SeoSettings = {
  field: ContentField;
  description: string;
  /** Used by the previews when there is no description, such as the summary. */
  fallbackDescription?: string;
  title: string;
  imageUrl?: string;
  /** The AI panel for the description while it is open. */
  aiPanel?: ReactNode;
};

type EntrySettingsPanelProps = {
  siteId: string;
  typeKey: string;
  entryId: string;
  detail?: ContentEntryDetail;
  schema: ContentSchema;
  taxonomyBindings: ContentTypeTaxonomyBinding[];
  workflowName?: string;
  stageKey: string;
  canSchedule: boolean;
  scheduledAt: string;
  timeZoneLabel: string;
  slug: string;
  /** The type holds one entry, which is read without a slug. */
  isSingle: boolean;
  bylinesEnabled: boolean;
  /** Who an entry without saved details is by, such as a new one. */
  defaultAuthor: AuthorOption | null;
  detailChanges: VersionDetailChanges;
  /** Whether an empty slug is generated from the title. */
  hasTitleField: boolean;
  taxonomyTermIds: Record<string, string[]>;
  readOnly: boolean;
  dispatchDraft: Dispatch<ContentEditorDraftAction>;
  onFieldChange: (fieldKey: string, value: unknown) => void;
  /** Opens AI assist for a field; leave undefined when AI is unavailable. */
  onOpenAI?: (fieldKey: string) => void;
  onRestoreVersion: (versionId: string) => void;
  onArchive: () => void;
  onDelete: () => void;
  /** Splits the panel into Entry and SEO tabs. */
  seo?: SeoSettings;
};

/**
 * The content editor's settings panel: publishing, URL, taxonomies, history
 * and lifecycle, plus the SEO tab when the type has a meta description.
 *
 * Memoized, so pass stable callbacks and values: the editor re-renders on
 * every keystroke in the body, and none of that typing reaches this panel.
 */
export const EntrySettingsPanel = memo(function EntrySettingsPanel({
  siteId,
  typeKey,
  entryId,
  detail,
  schema,
  taxonomyBindings,
  workflowName,
  stageKey,
  canSchedule,
  scheduledAt,
  timeZoneLabel,
  slug,
  isSingle,
  bylinesEnabled,
  defaultAuthor,
  detailChanges,
  hasTitleField,
  taxonomyTermIds,
  readOnly,
  dispatchDraft,
  onFieldChange,
  onOpenAI,
  onRestoreVersion,
  onArchive,
  onDelete,
  seo,
}: EntrySettingsPanelProps) {
  const { t } = useTranslation('content');
  const isEditing = Boolean(entryId);
  const draftVersion = detail?.draft_version;
  const { data: usage } = useUsage(siteId, 'content', entryId);

  const taxonomyControls = taxonomyBindings.flatMap((binding) => {
    const taxonomyKey = bindingTaxonomyKey(binding);
    if (!taxonomyKey) return [];
    const name = binding.taxonomy_definition?.name || taxonomyKey;
    const picker = {
      siteId,
      taxonomyKey,
      label: name,
      searchPlaceholder: t('settings.searchTaxonomy', {
        name: name.toLocaleLowerCase(),
      }),
      selectedTermIds: taxonomyTermIds[taxonomyKey] || [],
      knownTerms: [
        ...(detail?.draft_taxonomies?.[taxonomyKey] ?? []),
        ...(detail?.published_taxonomies?.[taxonomyKey] ?? []),
        ...(detail?.scheduled_taxonomies?.[taxonomyKey] ?? []),
      ],
      onChange: (termIds: string[]) =>
        dispatchDraft({ type: 'taxonomyChanged', taxonomyKey, termIds }),
    };
    const control = binding.is_multiple ? (
      <TermMultiSelect key={taxonomyKey} {...picker} />
    ) : (
      <TermSelect
        key={taxonomyKey}
        {...picker}
        placeholder={t('settings.selectTaxonomy', { name })}
        clearLabel={t('fields.none')}
      />
    );
    return [{ key: taxonomyKey, name, control }];
  });

  const entrySettings = (
    <>
      <PublishSection
        isSaved={isEditing}
        workflowName={workflowName}
        stageKey={stageKey}
        hasPublishedVersion={Boolean(detail?.entry.published_version_id)}
        publishedAt={detail?.entry.published_at}
        lastPublishedAt={detail?.entry.last_published_at}
        entryScheduledAt={detail?.entry.scheduled_at}
        canSchedule={canSchedule}
        scheduledAt={scheduledAt}
        onScheduleChange={(value) =>
          dispatchDraft({ type: 'scheduleChanged', value })
        }
        timeZoneLabel={timeZoneLabel}
        disabled={readOnly}
      />

      {!isSingle && (
        <EditorPanelSection collapsible title={t('settings.url')}>
          <div className="space-y-2">
            <div className="relative">
              <span
                aria-hidden="true"
                className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 font-mono text-sm text-muted-foreground"
              >
                /
              </span>
              <Input
                id="entry-slug"
                aria-label={t('settings.slug')}
                aria-describedby="entry-slug-hint"
                placeholder="url-slug"
                value={slug}
                disabled={readOnly}
                onChange={(event) =>
                  dispatchDraft({
                    type: 'slugChanged',
                    value: event.target.value,
                  })
                }
                className="pl-6 font-mono text-sm"
              />
            </div>
            <p id="entry-slug-hint" className="text-xs text-muted-foreground">
              {hasTitleField
                ? t('settings.slugFromTitle')
                : t('settings.slugAutomatic')}
            </p>
          </div>
        </EditorPanelSection>
      )}

      <BylineSection
        siteId={siteId}
        author={
          detailChanges.author !== undefined
            ? detailChanges.author
            : detail
              ? (detail.author ?? null)
              : defaultAuthor
        }
        showAuthor={
          detailChanges.showAuthor ?? draftVersion?.show_author ?? true
        }
        publishedAt={
          detailChanges.publishedAt ??
          toScheduleInstant(draftVersion?.published_at)
        }
        bylinesEnabled={bylinesEnabled}
        disabled={readOnly}
        onChange={(value) => dispatchDraft({ type: 'detailsChanged', value })}
      />

      {/* Every taxonomy in one group; each is named when there are several. */}
      {taxonomyControls.length > 0 && (
        <EditorPanelSection
          collapsible
          title={
            taxonomyControls.length === 1
              ? taxonomyControls[0].name
              : t('settings.taxonomies')
          }
        >
          <div className="space-y-4">
            {taxonomyControls.map(({ key, name, control }) => (
              <fieldset
                key={key}
                disabled={readOnly}
                aria-disabled={readOnly}
                aria-label={taxonomyControls.length === 1 ? name : undefined}
                className="min-w-0"
              >
                {taxonomyControls.length > 1 && (
                  <legend className="mb-2 text-xs text-muted-foreground">
                    {name}
                  </legend>
                )}
                {control}
              </fieldset>
            ))}
          </div>
        </EditorPanelSection>
      )}

      {isEditing && (
        <ContentVersionHistory
          siteId={siteId}
          typeKey={typeKey}
          entryId={entryId}
          schema={schema}
          onRestore={detail?.entry.is_archived ? undefined : onRestoreVersion}
        />
      )}

      {usage && usage.total > 0 && (
        <EditorPanelSection collapsible title={t('settings.usedIn')}>
          <UsageList usage={usage} linked />
        </EditorPanelSection>
      )}

      {isEditing && (
        <EditorPanelSection collapsible title={t('settings.lifecycle')}>
          {!detail?.entry.is_archived ? (
            <Button
              variant="outline"
              className="w-full text-muted-foreground hover:text-foreground"
              onClick={onArchive}
            >
              <Archive className="h-4 w-4" />
              {t('settings.archive')}
            </Button>
          ) : (
            <Button variant="destructive" className="w-full" onClick={onDelete}>
              <Trash2 className="h-4 w-4" />
              {t('settings.deletePermanently')}
            </Button>
          )}
        </EditorPanelSection>
      )}
    </>
  );

  if (!seo) return entrySettings;

  return (
    <Tabs defaultValue="entry" className="gap-0">
      <div className="border-b border-border bg-background px-4 py-3 sm:px-5 lg:sticky lg:top-0 lg:z-10">
        <TabsList className="w-full">
          <TabsTrigger value="entry">{t('settings.entryTab')}</TabsTrigger>
          <TabsTrigger value="seo">{t('settings.seoTab')}</TabsTrigger>
        </TabsList>
      </div>
      {/* Kept mounted so switching tabs keeps each tab's state, such as
          loaded version history. */}
      <TabsContent
        value="entry"
        forceMount
        className="data-[state=inactive]:hidden"
      >
        {entrySettings}
      </TabsContent>
      <TabsContent
        value="seo"
        forceMount
        className="data-[state=inactive]:hidden"
      >
        <SearchPreviewSection
          fieldLabel={seo.field.label}
          description={seo.description}
          fallbackDescription={seo.fallbackDescription}
          title={seo.title}
          slug={slug}
          maxLength={seo.field.max_length}
          onDescriptionChange={(value) => onFieldChange(seo.field.key, value)}
          disabled={readOnly}
          action={
            onOpenAI &&
            !readOnly && (
              <AIAssistButton
                label={t('settings.aiAssistFor', { field: seo.field.label })}
                onClick={() => onOpenAI(seo.field.key)}
                className="-mr-1.5 size-7"
              />
            )
          }
        >
          {seo.aiPanel}
        </SearchPreviewSection>
        <SocialCardPreview
          title={seo.title}
          description={seo.description || seo.fallbackDescription}
          imageUrl={seo.imageUrl}
        />
      </TabsContent>
    </Tabs>
  );
});
