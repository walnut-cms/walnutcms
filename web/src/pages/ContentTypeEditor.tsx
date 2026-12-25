import { Database, LockSimple } from '@phosphor-icons/react';
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate, useParams } from 'react-router';
import { toast } from 'sonner';
import { ContentTypeSettings } from '@/components/content-types/ContentTypeSettings';
import {
  type ContentTypeDraft,
  canShareField,
  contentTypeToDraft,
  DEFAULT_WORKFLOW_KEY,
  draftToPayload,
  newContentTypeDraft,
  validateContentTypeDraft,
} from '@/components/content-types/contentTypeDraft';
import {
  FieldBuilderProvider,
  FieldList,
  useFieldBuilderState,
} from '@/components/content-types/FieldBuilder';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Notice } from '@/components/ui/notice';
import {
  BackLink,
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { Skeleton } from '@/components/ui/skeleton';
import { removeOnSaveNote, useConfirmDelete } from '@/hooks/useConfirmDelete';
import {
  useContentType,
  useContentTypes,
  useCreateContentType,
  useUpdateContentType,
} from '@/hooks/useContent';
import { useUpdateContentTypeSettings } from '@/hooks/useLocalization';
import { useSiteStore } from '@/hooks/useSites';
import { useTaxonomies } from '@/hooks/useTaxonomies';
import { useUnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard';
import { useWorkflows } from '@/hooks/useWorkflows';
import type { ContentField, ContentType } from '@/lib/api';
import { getDraftKey } from '@/lib/draftKey';
import { slugifyKey } from '@/lib/machineKey';
import { errorMessage } from '@/lib/utils';

const LIST_PATH = '/content-types';

/** Creates a content type at `/content-types/new`, or edits one by its key. */
export function ContentTypeEditor() {
  const { typeKey = '' } = useParams<{ typeKey: string }>();
  const isNew = !typeKey;
  const siteId = useSiteStore();
  const contentType = useContentType(siteId, typeKey);
  const workflows = useWorkflows(siteId);
  const { t } = useTranslation('contentTypes');

  if (!siteId) {
    return (
      <Page>
        <BackLink to={LIST_PATH}>{t('list.title')}</BackLink>
        <p className="text-sm text-muted-foreground">
          {t('editor.selectSite')}
        </p>
      </Page>
    );
  }

  if (!isNew && contentType.isError) {
    return (
      <Page>
        <BackLink to={LIST_PATH}>{t('list.title')}</BackLink>
        <EmptyState>
          <EmptyStateTitle>{t('editor.notFound')}</EmptyStateTitle>
          <EmptyStateDescription>
            {t('editor.notFoundHint')}
          </EmptyStateDescription>
        </EmptyState>
      </Page>
    );
  }

  // A new type starts on the site's default workflow, so wait for the list.
  if ((!isNew && !contentType.data) || (isNew && workflows.isPending)) {
    return (
      <Page>
        <BackLink to={LIST_PATH}>{t('list.title')}</BackLink>
        <div className="space-y-2">
          <Skeleton className="h-8 w-64" />
          <Skeleton className="h-4 w-96 max-w-full" />
        </div>
        <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_340px]">
          <Skeleton className="h-96 rounded-xl" />
          <Skeleton className="h-96 rounded-xl" />
        </div>
      </Page>
    );
  }

  const defaultWorkflowKey =
    workflows.data?.find((workflow) => workflow.key === DEFAULT_WORKFLOW_KEY)
      ?.key ||
    workflows.data?.[0]?.key ||
    DEFAULT_WORKFLOW_KEY;

  return (
    <ContentTypeForm
      key={`${siteId}-${typeKey || 'new'}`}
      siteId={siteId}
      contentType={isNew ? undefined : contentType.data}
      defaultWorkflowKey={defaultWorkflowKey}
    />
  );
}

/** Every field's draft key, nested fields included. */
function fieldDraftKeys(fields: ContentField[]): string[] {
  return fields.flatMap((field) => [
    getDraftKey(field),
    ...(field.blocks || []).flatMap((block) => fieldDraftKeys(block.fields)),
  ]);
}

function serialize(draft: ContentTypeDraft) {
  return JSON.stringify(draftToPayload(draft));
}

function ContentTypeForm({
  siteId,
  contentType,
  defaultWorkflowKey,
}: {
  siteId: string;
  contentType?: ContentType;
  defaultWorkflowKey: string;
}) {
  const { t } = useTranslation(['contentTypes', 'common']);
  const navigate = useNavigate();
  const isNew = !contentType;
  // Built-in types are reconciled by the server on every start, so it
  // refuses changes to them.
  const readOnly = Boolean(contentType?.is_system);

  const { data: contentTypes = [] } = useContentTypes(siteId);
  const { data: workflows = [] } = useWorkflows(siteId);
  const taxonomies = useTaxonomies(siteId);
  const createContentType = useCreateContentType();
  const updateContentType = useUpdateContentType();
  const updateSettings = useUpdateContentTypeSettings();
  const saving =
    createContentType.isPending ||
    updateContentType.isPending ||
    updateSettings.isPending;

  const [draft, setDraft] = useState<ContentTypeDraft>(() =>
    contentType
      ? contentTypeToDraft(contentType)
      : newContentTypeDraft(defaultWorkflowKey),
  );
  const [baseline, setBaseline] = useState(() => serialize(draft));
  const [savedFieldKeys] = useState(
    () => new Set(isNew ? [] : fieldDraftKeys(draft.fields)),
  );
  // A new type's key follows its name until the key is typed in.
  const [keyFollowsName, setKeyFollowsName] = useState(isNew);
  // Problems show beside their inputs only after the first save attempt, so
  // a half-filled form is not covered in errors while it is being written.
  const [showErrors, setShowErrors] = useState(false);
  const builder = useFieldBuilderState();

  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const confirmRemoval = (subject: string, isBlank: boolean) =>
    isBlank
      ? Promise.resolve(true)
      : confirmDelete({
          title: t('common:confirm.removeTitle', { subject }),
          confirmLabel: t('common:actions.remove'),
          description: removeOnSaveNote(),
        });

  const isDirty = serialize(draft) !== baseline;
  const { requestLeave, dialog: unsavedChangesDialog } = useUnsavedChangesGuard(
    { isDirty },
  );

  const takenKeys = useMemo(
    () => new Set(contentTypes.map((type) => type.key)),
    [contentTypes],
  );
  const validation = useMemo(
    () => validateContentTypeDraft(draft, { isNew, takenKeys }),
    [draft, isNew, takenKeys],
  );
  const errors = showErrors ? validation : undefined;

  const otherTypes = useMemo(
    () => contentTypes.map((type) => ({ key: type.key, name: type.name })),
    [contentTypes],
  );

  const update = (patch: Partial<ContentTypeDraft>) =>
    setDraft((current) => ({ ...current, ...patch }));

  const changeName = (name: string) =>
    setDraft((current) => ({
      ...current,
      name,
      key: keyFollowsName ? slugifyKey(name) : current.key,
    }));

  const changeKey = (key: string) => {
    setKeyFollowsName(false);
    update({ key });
  };

  // Renaming the field entries take their title or slug from keeps it chosen.
  const changeFields = (fields: ContentField[]) =>
    setDraft((current) => {
      const renamed = new Map<string, string>();
      for (const field of fields) {
        const previous = current.fields.find(
          (item) => getDraftKey(item) === getDraftKey(field),
        );
        if (previous && previous.key !== field.key) {
          renamed.set(previous.key, field.key);
        }
      }
      return {
        ...current,
        fields,
        title_field: renamed.get(current.title_field) ?? current.title_field,
        slug_field: renamed.get(current.slug_field) ?? current.slug_field,
      };
    });

  const allFieldKeys = fieldDraftKeys(draft.fields);
  const anyOpen = allFieldKeys.some((key) => builder.isOpen(key));

  const handleSave = async () => {
    // A built-in type changes only what each site decides for itself.
    if (contentType && readOnly) {
      try {
        await updateSettings.mutateAsync({
          siteId,
          typeKey: contentType.key,
          input: {
            bylines_enabled: draft.bylines_enabled,
            is_localized: draft.is_localized,
            preview_path: draft.preview_path.trim(),
          },
        });
        setBaseline(serialize(draft));
        toast.success(t('editor.saved'));
      } catch (error) {
        toast.error(errorMessage(error, t('editor.saveFailed')));
      }
      return;
    }
    if (validation.summary) {
      setShowErrors(true);
      builder.setOpen(validation.open, true);
      toast.error(validation.summary);
      // Take the person to the first input that needs fixing.
      requestAnimationFrame(() => {
        document.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
      });
      return;
    }

    const payload = draftToPayload(draft);
    try {
      if (contentType) {
        await updateContentType.mutateAsync({
          siteId,
          typeKey: contentType.key,
          payload,
        });
        setBaseline(JSON.stringify(payload));
        setShowErrors(false);
        toast.success(t('editor.saved'));
      } else {
        const created = await createContentType.mutateAsync({
          siteId,
          payload,
        });
        setBaseline(JSON.stringify(payload));
        toast.success(t('editor.created'));
        navigate(`${LIST_PATH}/${created.key}`, { replace: true });
      }
    } catch (error) {
      toast.error(errorMessage(error, t('editor.saveFailed')));
    }
  };

  const title = isNew ? t('list.new') : contentType.name;

  return (
    <Page>
      <BackLink to={LIST_PATH}>{t('list.title')}</BackLink>

      <PageHeader>
        <PageHeading>
          <PageTitle>{title}</PageTitle>
          {!readOnly && (
            <PageDescription>
              {isNew ? t('editor.newDescription') : t('editor.editDescription')}
            </PageDescription>
          )}
        </PageHeading>
        {(!readOnly || isDirty) && (
          <PageActions>
            <Button
              variant="outline"
              onClick={() => requestLeave(() => navigate(LIST_PATH))}
            >
              {t('common:actions.cancel')}
            </Button>
            <Button
              onClick={() => void handleSave()}
              disabled={saving || (!isNew && !isDirty)}
            >
              {saving
                ? t('common:actions.saving')
                : isNew
                  ? t('editor.create')
                  : t('editor.save')}
            </Button>
          </PageActions>
        )}
      </PageHeader>

      {readOnly && (
        <Notice>
          <LockSimple />
          <p>{t('editor.builtinNotice')}</p>
        </Notice>
      )}

      <FieldBuilderProvider
        value={{
          isOpen: builder.isOpen,
          toggle: builder.toggle,
          open: (key) => builder.setOpen([key], true),
          followsLabel: builder.followsLabel,
          setFollowsLabel: builder.setFollowsLabel,
          isSaved: (key) => savedFieldKeys.has(key),
          errors: errors?.items ?? {},
          titleFieldKey: draft.title_field,
          canShare: (field) => canShareField(field, draft),
          contentTypes: otherTypes,
          readOnly,
          confirmRemoval,
        }}
      >
        <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_340px]">
          <Card>
            <CardHeader>
              <CardTitle role="heading" aria-level={2}>
                {t('editor.fields')}
              </CardTitle>
              <CardDescription>{t('editor.fieldsHint')}</CardDescription>
              {draft.fields.length > 1 && (
                <CardAction>
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() =>
                      anyOpen
                        ? builder.closeAll()
                        : builder.setOpen(allFieldKeys, true)
                    }
                  >
                    {anyOpen ? t('editor.collapseAll') : t('editor.expandAll')}
                  </Button>
                </CardAction>
              )}
            </CardHeader>
            <CardContent className="p-0 sm:p-0">
              {draft.fields.length === 0 && (
                <EmptyState className="m-5 sm:m-6">
                  <EmptyStateIcon>
                    <Database />
                  </EmptyStateIcon>
                  <EmptyStateTitle>{t('editor.noFields')}</EmptyStateTitle>
                  <EmptyStateDescription
                    className={errors?.fields ? 'text-destructive' : undefined}
                  >
                    {errors?.fields ?? t('editor.noFieldsHint')}
                  </EmptyStateDescription>
                </EmptyState>
              )}
              <FieldList fields={draft.fields} onChange={changeFields} />
            </CardContent>
          </Card>

          <Card className="lg:sticky lg:top-6">
            <ContentTypeSettings
              draft={draft}
              errors={errors}
              isNew={isNew}
              readOnly={readOnly}
              siteSettingsEditable
              workflows={workflows}
              taxonomies={taxonomies.data ?? []}
              taxonomiesLoading={taxonomies.isLoading}
              onNameChange={changeName}
              onKeyChange={changeKey}
              onChange={update}
            />
          </Card>
        </div>
      </FieldBuilderProvider>

      {confirmDeleteDialog}
      {unsavedChangesDialog}
    </Page>
  );
}
