import { CaretDown, FileText, Plus } from '@phosphor-icons/react';
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate, useParams } from 'react-router';
import { toast } from 'sonner';
import { FormEmailsCard } from '@/components/forms/FormEmailsCard';
import { FormFieldRow } from '@/components/forms/FormFieldRow';
import {
  type FieldDraft,
  formSlugFromName,
  newFieldDraft,
  newOptionDraft,
  type OptionDraft,
  PLACEHOLDER_TYPES,
  sanitizeSlugInput,
  toFieldDrafts,
  toFormSchema,
  validateFieldDrafts,
} from '@/components/forms/formDrafts';
import {
  emptyFormEmail,
  formEmailErrors,
  usedFieldKeys,
} from '@/components/forms/formEmail';
import {
  FormTranslations,
  useHasSeveralLocales,
} from '@/components/localization/EntityTranslations';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { CopyButton } from '@/components/ui/copy-button';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Field, fieldDescribedBy } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  BackLink,
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { removeOnSaveNote, useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useForm, useSaveForm } from '@/hooks/useForms';
import { useSite, useSiteStore } from '@/hooks/useSites';
import type { Form, FormFieldType } from '@/lib/api';
import { dedupeKey, slugifyKey } from '@/lib/machineKey';
import { cn, errorMessage } from '@/lib/utils';

export function FormEditor() {
  const { t } = useTranslation('forms');
  const { formId } = useParams<{ formId: string }>();
  const siteId = useSiteStore();
  const isEditing = !!formId;

  const { data: site } = useSite(siteId);
  const { data: form, isLoading: formLoading } = useForm(siteId, formId);

  if (!siteId) {
    return (
      <Card>
        <CardContent className="py-12 text-center text-muted-foreground">
          {t('editor.selectSite')}
        </CardContent>
      </Card>
    );
  }

  if (isEditing && formLoading) {
    return (
      <div className="flex items-center justify-center h-64">
        <p className="text-muted-foreground">{t('editor.loading')}</p>
      </div>
    );
  }

  return (
    <FormEditorContent
      key={`${formId || 'new'}-${siteId}`}
      siteId={siteId}
      formId={formId}
      publicApiBaseURL={site?.public_api_base_url || ''}
      form={form}
    />
  );
}

function FormEditorContent({
  siteId,
  formId,
  publicApiBaseURL,
  form,
}: {
  siteId: string;
  formId?: string;
  publicApiBaseURL: string;
  form?: Form;
}) {
  const { t } = useTranslation(['forms', 'common']);
  const navigate = useNavigate();
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  // Rows with nothing entered yet are removed without asking.
  const confirmRemoval = (title: string, isBlank: boolean) =>
    isBlank
      ? Promise.resolve(true)
      : confirmDelete({
          title,
          confirmLabel: t('common:actions.remove'),
          description: removeOnSaveNote(),
        });
  const isEditing = !!formId;
  // Editing starts from the form's responses page, so it returns there.
  const backTo = formId ? `/forms/${formId}` : '/forms';
  const [name, setName] = useState(form?.name || '');
  const [slug, setSlug] = useState(form?.slug || '');
  const [description, setDescription] = useState(form?.description || '');
  const [isActive, setIsActive] = useState(form?.is_active ?? true);
  const [fields, setFields] = useState<FieldDraft[]>(() =>
    toFieldDrafts(form?.schema?.fields ?? []),
  );
  // The server leaves the emails out for someone who may not manage them.
  const managesEmail = !form || Boolean(form.email);
  const [email, setEmail] = useState(() => form?.email ?? emptyFormEmail());
  // Problems show beside their inputs only after the first save attempt, so
  // a half-filled form is not covered in errors while it is being written.
  const [showErrors, setShowErrors] = useState(false);
  // A new form starts with its details open; an existing one goes straight
  // to its fields, which is what people usually come back to change.
  const [detailsOpen, setDetailsOpen] = useState(!isEditing);

  const saveForm = useSaveForm(siteId, formId);

  // An empty slug keeps the current one when editing, and is generated from
  // the name by the server when creating.
  const fallbackSlug = isEditing ? (form?.slug ?? '') : formSlugFromName(name);
  const endpoint = `${publicApiBaseURL}/form/${slug.replace(/-+$/, '') || fallbackSlug}`;

  const validation = useMemo(() => validateFieldDrafts(fields), [fields]);
  const schema = useMemo(() => toFormSchema(fields), [fields]);
  const emailErrors = useMemo(
    () => formEmailErrors(email, schema.fields),
    [email, schema],
  );
  const nameError =
    showErrors && !name.trim() ? t('editor.nameMissing') : undefined;
  const fieldErrors = showErrors ? validation.byField : {};

  const updateField = (id: string, patch: Partial<FieldDraft>) => {
    setFields((prev) =>
      prev.map((field) => (field._id === id ? { ...field, ...patch } : field)),
    );
  };

  const handleLabelChange = (id: string, label: string) => {
    // An email that already uses the answer keeps pointing at it.
    const usedKeys = usedFieldKeys(email);
    setFields((prev) =>
      prev.map((field) => {
        if (field._id !== id) return field;
        if (field._keyEdited || usedKeys.has(field.key)) {
          return { ...field, label };
        }
        const taken = new Set(
          prev.filter((f) => f._id !== id).map((f) => f.key),
        );
        return { ...field, label, key: dedupeKey(slugifyKey(label), taken) };
      }),
    );
  };

  const handleTypeChange = (id: string, type: FormFieldType) => {
    setFields((prev) =>
      prev.map((field) => {
        if (field._id !== id) return field;
        const next: FieldDraft = { ...field, type };
        if (type === 'select' && next.options.length === 0) {
          next.options = [newOptionDraft()];
        }
        if (type !== 'select') {
          next.options = [];
        }
        if (!PLACEHOLDER_TYPES.includes(type)) {
          next.placeholder = undefined;
        }
        return next;
      }),
    );
  };

  const moveField = (index: number, direction: -1 | 1) => {
    setFields((prev) => {
      const target = index + direction;
      if (target < 0 || target >= prev.length) return prev;
      const next = [...prev];
      [next[index], next[target]] = [next[target], next[index]];
      return next;
    });
  };

  const addField = () => {
    const draft = newFieldDraft();
    setFields((prev) => [...prev, draft]);
    requestAnimationFrame(() => {
      document.getElementById(`field-label-${draft._id}`)?.focus();
    });
  };

  const anyFieldExpanded = fields.some((field) => field._expanded);
  const setAllExpanded = (expanded: boolean) =>
    setFields((prev) =>
      prev.map((field) =>
        field._expanded === expanded
          ? field
          : { ...field, _expanded: expanded },
      ),
    );

  const removeField = async (field: FieldDraft) => {
    const confirmed = await confirmRemoval(
      field.label
        ? t('editor.removeField', { label: field.label })
        : t('editor.removeFieldUnnamed'),
      !field.label && !field.key,
    );
    if (!confirmed) return;
    setFields((prev) => prev.filter((item) => item._id !== field._id));
  };

  const updateOption = (
    fieldId: string,
    optionId: string,
    patch: Partial<OptionDraft>,
  ) => {
    setFields((prev) =>
      prev.map((field) =>
        field._id === fieldId
          ? {
              ...field,
              options: field.options.map((option) =>
                option._id === optionId ? { ...option, ...patch } : option,
              ),
            }
          : field,
      ),
    );
  };

  const handleOptionLabelChange = (
    fieldId: string,
    optionId: string,
    label: string,
  ) => {
    setFields((prev) =>
      prev.map((field) => {
        if (field._id !== fieldId) return field;
        return {
          ...field,
          options: field.options.map((option) => {
            if (option._id !== optionId) return option;
            if (option._valueEdited) return { ...option, label };
            const taken = new Set(
              field.options
                .filter((item) => item._id !== optionId)
                .map((item) => item.value),
            );
            return {
              ...option,
              label,
              value: dedupeKey(slugifyKey(label), taken),
            };
          }),
        };
      }),
    );
  };

  const addOption = (fieldId: string) => {
    setFields((prev) =>
      prev.map((field) =>
        field._id === fieldId
          ? { ...field, options: [...field.options, newOptionDraft()] }
          : field,
      ),
    );
  };

  const removeOption = async (fieldId: string, option: OptionDraft) => {
    const confirmed = await confirmRemoval(
      option.label
        ? t('editor.removeOption', { label: option.label })
        : t('editor.removeOptionUnnamed'),
      !option.label && !option.value,
    );
    if (!confirmed) return;
    setFields((prev) =>
      prev.map((field) =>
        field._id === fieldId
          ? {
              ...field,
              options: field.options.filter((item) => item._id !== option._id),
            }
          : field,
      ),
    );
  };

  const handleSave = () => {
    const problem = !name.trim()
      ? t('editor.nameRequired')
      : (validation.summary ?? Object.values(emailErrors).find(Boolean));
    if (problem) {
      setShowErrors(true);
      // Open every section with a problem, so its message can be seen.
      if (!name.trim()) setDetailsOpen(true);
      setFields((prev) =>
        prev.map((field) =>
          validation.byField[field._id] && !field._expanded
            ? { ...field, _expanded: true }
            : field,
        ),
      );
      toast.error(problem);
      // Take the person to the first input that needs fixing.
      requestAnimationFrame(() => {
        document.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
      });
      return;
    }

    saveForm.mutate(
      {
        name: name.trim(),
        slug: slug.replace(/-+$/, '') || undefined,
        description: description.trim() || undefined,
        is_active: isActive,
        schema,
        email: managesEmail ? email : undefined,
      },
      {
        onSuccess: () => {
          toast.success(isEditing ? t('editor.updated') : t('editor.created'));
          navigate(backTo);
        },
        onError: (error: Error) => {
          toast.error(errorMessage(error));
        },
      },
    );
  };

  return (
    <Page className="mx-auto max-w-3xl">
      <BackLink to={backTo}>
        {isEditing ? form?.name || t('editor.formFallback') : t('list.title')}
      </BackLink>

      <PageHeader>
        <PageHeading>
          <PageTitle>
            {isEditing ? t('editor.editTitle') : t('list.new')}
          </PageTitle>
          <PageDescription>
            {isEditing
              ? t('editor.editDescription')
              : t('editor.newDescription')}
          </PageDescription>
        </PageHeading>
        <PageActions>
          <Button variant="outline" onClick={() => navigate(backTo)}>
            {t('common:actions.cancel')}
          </Button>
          <Button onClick={handleSave} disabled={saveForm.isPending}>
            {saveForm.isPending
              ? t('common:actions.saving')
              : isEditing
                ? t('editor.saveChanges')
                : t('editor.create')}
          </Button>
        </PageActions>
      </PageHeader>

      <Card>
        <CardHeader className="p-0 sm:px-0">
          <h2>
            <button
              type="button"
              aria-expanded={detailsOpen}
              aria-controls="form-details"
              onClick={() => setDetailsOpen((open) => !open)}
              className={cn(
                'flex w-full items-start gap-4 rounded-t-xl px-5 pt-4 text-left outline-none focus-visible:ring-[3px] focus-visible:ring-ring/35 focus-visible:ring-inset sm:px-6',
                detailsOpen ? 'pb-3' : 'pb-4',
              )}
            >
              <span className="min-w-0 flex-1">
                <span className="block font-display text-base font-semibold leading-6">
                  {t('editor.details.title')}
                </span>
                <span className="mt-1 block truncate text-sm text-muted-foreground">
                  {detailsOpen
                    ? t('editor.details.summary')
                    : [
                        name.trim() || t('editor.untitled'),
                        `/form/${slug.replace(/-+$/, '') || fallbackSlug}`,
                        isActive
                          ? t('editor.details.accepting')
                          : t('editor.details.notAccepting'),
                      ].join(' · ')}
                </span>
              </span>
              <CaretDown
                aria-hidden="true"
                className={cn(
                  'mt-1 size-4 shrink-0 text-muted-foreground transition-transform duration-150 ease-out motion-reduce:transition-none',
                  detailsOpen && 'rotate-180',
                )}
              />
            </button>
          </h2>
        </CardHeader>
        {detailsOpen && (
          <CardContent id="form-details" className="space-y-5">
            <Field
              id="form-name"
              label={t('editor.details.name')}
              error={nameError}
            >
              <Input
                id="form-name"
                value={name}
                onChange={(event) => setName(event.target.value)}
                placeholder={t('editor.details.namePlaceholder')}
                aria-invalid={nameError ? true : undefined}
                aria-describedby={fieldDescribedBy(
                  'form-name',
                  false,
                  nameError,
                )}
              />
            </Field>

            <Field
              id="form-slug"
              label={t('editor.details.slug')}
              hint={
                isEditing
                  ? t('editor.details.slugEditHint')
                  : t('editor.details.slugNewHint')
              }
            >
              <Input
                id="form-slug"
                className="font-mono text-sm"
                value={slug}
                onChange={(event) =>
                  setSlug(sanitizeSlugInput(event.target.value))
                }
                placeholder={fallbackSlug}
                aria-describedby={fieldDescribedBy('form-slug', true)}
              />
              <div className="flex min-w-0 items-center gap-2 rounded-lg bg-muted py-1 pr-1 pl-3">
                <span className="shrink-0 text-xs text-muted-foreground">
                  {t('editor.details.endpoint')}
                </span>
                <code
                  className="min-w-0 flex-1 truncate font-mono text-xs"
                  title={endpoint}
                >
                  {endpoint}
                </code>
                <CopyButton
                  value={endpoint}
                  label={t('actions.copyEndpoint')}
                  variant="ghost"
                  size="icon-xs"
                />
              </div>
            </Field>

            <Field
              id="form-description"
              label={t('editor.details.description')}
              hint={t('editor.details.descriptionHint')}
            >
              <Textarea
                id="form-description"
                className="min-h-16"
                value={description}
                onChange={(event) => setDescription(event.target.value)}
                placeholder={t('editor.details.optional')}
                aria-describedby={fieldDescribedBy('form-description', true)}
              />
            </Field>

            <div className="flex items-start justify-between gap-6 border-t border-border pt-5">
              <div className="space-y-0.5">
                <Label htmlFor="form-active">
                  {t('editor.details.active')}
                </Label>
                <p
                  id="form-active-hint"
                  className="text-sm text-muted-foreground"
                >
                  {t('editor.details.activeHint')}
                </p>
              </div>
              <Switch
                id="form-active"
                checked={isActive}
                onCheckedChange={setIsActive}
                aria-describedby="form-active-hint"
              />
            </div>
          </CardContent>
        )}
      </Card>

      <Card>
        <CardHeader>
          <CardTitle role="heading" aria-level={2}>
            {t('editor.fields.title')}
          </CardTitle>
          <CardDescription>{t('editor.fields.description')}</CardDescription>
          {fields.length > 1 && (
            <CardAction>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setAllExpanded(!anyFieldExpanded)}
              >
                {anyFieldExpanded
                  ? t('editor.fields.collapseAll')
                  : t('editor.fields.expandAll')}
              </Button>
            </CardAction>
          )}
        </CardHeader>
        <CardContent className="p-0 sm:p-0">
          {fields.length === 0 ? (
            <EmptyState className="m-5 sm:m-6">
              <EmptyStateIcon>
                <FileText />
              </EmptyStateIcon>
              <EmptyStateTitle>{t('editor.fields.empty')}</EmptyStateTitle>
              <EmptyStateDescription
                className={showErrors ? 'text-destructive' : undefined}
              >
                {showErrors
                  ? t('editor.fields.emptyRequired')
                  : t('editor.fields.emptyHint')}
              </EmptyStateDescription>
              <Button variant="outline" className="mt-5" onClick={addField}>
                <Plus className="h-4 w-4" />
                {t('editor.fields.add')}
              </Button>
            </EmptyState>
          ) : (
            <>
              <ol className="divide-y divide-border">
                {fields.map((field, index) => (
                  <FormFieldRow
                    key={field._id}
                    field={field}
                    index={index}
                    count={fields.length}
                    errors={fieldErrors[field._id]}
                    onLabelChange={(label) =>
                      handleLabelChange(field._id, label)
                    }
                    onTypeChange={(type) => handleTypeChange(field._id, type)}
                    onChange={(patch) => updateField(field._id, patch)}
                    onOptionLabelChange={(optionId, label) =>
                      handleOptionLabelChange(field._id, optionId, label)
                    }
                    onOptionChange={(optionId, patch) =>
                      updateOption(field._id, optionId, patch)
                    }
                    onAddOption={() => addOption(field._id)}
                    onRemoveOption={(option) =>
                      void removeOption(field._id, option)
                    }
                    onMove={(direction) => moveField(index, direction)}
                    onToggle={() =>
                      updateField(field._id, { _expanded: !field._expanded })
                    }
                    onRemove={() => void removeField(field)}
                  />
                ))}
              </ol>
              <div className="border-t border-border px-5 py-4 sm:px-6">
                <Button variant="outline" onClick={addField}>
                  <Plus className="h-4 w-4" />
                  {t('editor.fields.add')}
                </Button>
              </div>
            </>
          )}
        </CardContent>
      </Card>

      {managesEmail && (
        <FormEmailsCard
          siteId={siteId}
          draft={{ name, schema, email }}
          errors={showErrors ? emailErrors : {}}
          problem={validation.summary}
          onChange={setEmail}
        />
      )}

      {form && <FormTranslationsCard siteId={siteId} form={form} />}
      {confirmDeleteDialog}
    </Page>
  );
}

function FormTranslationsCard({
  siteId,
  form,
}: {
  siteId: string;
  form: Form;
}) {
  const { t } = useTranslation(['forms', 'common']);
  if (!useHasSeveralLocales(siteId)) return null;
  return (
    <Card>
      <CardHeader>
        <CardTitle role="heading" aria-level={2}>
          {t('common:translations.sectionTitle')}
        </CardTitle>
        <CardDescription>{t('translations.description')}</CardDescription>
      </CardHeader>
      <CardContent>
        <FormTranslations siteId={siteId} form={form} />
      </CardContent>
    </Card>
  );
}
