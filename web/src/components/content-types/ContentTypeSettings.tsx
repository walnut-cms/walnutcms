import { Trans, useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { EditorPanelSection } from '@/components/editor/EditorPanelSection';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, fieldDescribedBy } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { SwitchField } from '@/components/ui/switch-field';
import { Textarea } from '@/components/ui/textarea';
import type { TaxonomyDefinition, WorkflowDefinition } from '@/lib/api';
import {
  type ContentTypeDraft,
  canNameEntries,
  type DraftErrors,
} from './contentTypeDraft';

const NO_FIELD = '__none__';

type ContentTypeSettingsProps = {
  draft: ContentTypeDraft;
  errors?: DraftErrors;
  isNew: boolean;
  readOnly: boolean;
  /**
   * Bylines, translation and preview stay editable on built-in types, whose
   * fields WalnutCMS keeps up to date: they are site choices, not schema.
   */
  siteSettingsEditable: boolean;
  workflows: WorkflowDefinition[];
  taxonomies: TaxonomyDefinition[];
  taxonomiesLoading: boolean;
  onNameChange: (name: string) => void;
  onKeyChange: (key: string) => void;
  onChange: (patch: Partial<ContentTypeDraft>) => void;
};

/**
 * The content type's own settings, beside its fields: what it is called, how
 * entries get their title and slug, how they are published, and which
 * taxonomies classify them.
 */
export function ContentTypeSettings({
  draft,
  errors,
  isNew,
  readOnly,
  siteSettingsEditable,
  workflows,
  taxonomies,
  taxonomiesLoading,
  onNameChange,
  onKeyChange,
  onChange,
}: ContentTypeSettingsProps) {
  const { t } = useTranslation(['contentTypes', 'common']);
  const nameable = draft.fields.filter(
    (field) => canNameEntries(field) && field.key,
  );

  return (
    <>
      <fieldset disabled={readOnly} className="min-w-0">
        <EditorPanelSection title={t('settings.details')}>
          <Field
            id="content-type-name"
            label={t('settings.name')}
            error={errors?.name}
          >
            <Input
              id="content-type-name"
              value={draft.name}
              maxLength={120}
              placeholder={t('settings.namePlaceholder')}
              autoFocus={isNew}
              onChange={(event) => onNameChange(event.target.value)}
              aria-invalid={errors?.name ? true : undefined}
              aria-describedby={fieldDescribedBy(
                'content-type-name',
                false,
                errors?.name,
              )}
            />
          </Field>
          <Field
            id="content-type-key"
            label={t('settings.key')}
            hint={isNew ? t('settings.keyHintNew') : t('settings.keyHint')}
            error={errors?.key}
          >
            <Input
              id="content-type-key"
              value={draft.key}
              className="font-mono text-sm"
              placeholder={t('settings.keyPlaceholder')}
              readOnly={!isNew}
              onChange={(event) => onKeyChange(event.target.value)}
              aria-invalid={errors?.key ? true : undefined}
              aria-describedby={fieldDescribedBy(
                'content-type-key',
                true,
                errors?.key,
              )}
            />
          </Field>
          <Field
            id="content-type-description"
            label={t('settings.description')}
            hint={t('settings.descriptionHint')}
          >
            <Textarea
              id="content-type-description"
              value={draft.description}
              className="min-h-16 resize-none"
              placeholder={t('builder.optional')}
              onChange={(event) =>
                onChange({ description: event.target.value })
              }
              aria-describedby={fieldDescribedBy(
                'content-type-description',
                true,
              )}
            />
          </Field>
        </EditorPanelSection>

        <EditorPanelSection title={t('settings.entries')}>
          <SwitchField
            id="content-type-single"
            label={t('settings.single')}
            hint={t('settings.singleHint')}
            checked={draft.is_single}
            disabled={readOnly}
            onCheckedChange={(is_single) => onChange({ is_single })}
          />
          <EntryFieldSelect
            id="content-type-title-field"
            label={t('settings.titleFrom')}
            hint={t('settings.titleFromHint')}
            value={draft.title_field}
            fields={nameable}
            error={errors?.titleField}
            readOnly={readOnly}
            onChange={(title_field) => onChange({ title_field })}
          />
          <EntryFieldSelect
            id="content-type-slug-field"
            label={t('settings.slugFrom')}
            hint={t('settings.slugFromHint')}
            value={draft.slug_field}
            fields={nameable}
            error={errors?.slugField}
            readOnly={readOnly}
            onChange={(slug_field) => onChange({ slug_field })}
          />
        </EditorPanelSection>

        <EditorPanelSection title={t('settings.publishing')}>
          <Field
            id="content-type-workflow"
            label={t('settings.workflow')}
            hint={
              workflows.find((workflow) => workflow.key === draft.workflow_key)
                ?.description || t('settings.workflowHint')
            }
          >
            <Select
              value={draft.workflow_key}
              disabled={readOnly}
              onValueChange={(workflow_key) => onChange({ workflow_key })}
            >
              <SelectTrigger
                id="content-type-workflow"
                className="w-full"
                aria-describedby={fieldDescribedBy(
                  'content-type-workflow',
                  true,
                )}
              >
                <SelectValue placeholder={t('settings.chooseWorkflow')} />
              </SelectTrigger>
              <SelectContent>
                {workflows.map((workflow) => (
                  <SelectItem key={workflow.key} value={workflow.key}>
                    {workflow.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <SwitchField
            id="content-type-public"
            label={t('settings.publicApi')}
            hint={t('settings.publicApiHint')}
            checked={draft.is_public}
            disabled={readOnly}
            onCheckedChange={(is_public) => onChange({ is_public })}
          />
        </EditorPanelSection>

        <EditorPanelSection title={t('settings.taxonomies')}>
          <TaxonomyBindings
            draft={draft}
            taxonomies={taxonomies}
            loading={taxonomiesLoading}
            readOnly={readOnly}
            onChange={(bindings) => onChange({ taxonomies: bindings })}
          />
        </EditorPanelSection>
      </fieldset>
      <SiteChoices
        draft={draft}
        readOnly={!siteSettingsEditable}
        onChange={onChange}
      />
    </>
  );
}

const PREVIEW_PLACEHOLDERS = ['{slug}', '{id}', '{locale}', '{type}'];

/**
 * What each site decides for itself: whether readers see authors, whether
 * entries are translated, and where the frontend shows a draft.
 */
function SiteChoices({
  draft,
  readOnly,
  onChange,
}: {
  draft: ContentTypeDraft;
  readOnly: boolean;
  onChange: (patch: Partial<ContentTypeDraft>) => void;
}) {
  const { t } = useTranslation('contentTypes');
  return (
    <fieldset disabled={readOnly} className="min-w-0">
      <EditorPanelSection title={t('settings.bylinesTitle')}>
        <SwitchField
          id="content-type-bylines"
          label={t('settings.bylines')}
          hint={t('settings.bylinesHint')}
          checked={draft.bylines_enabled}
          disabled={readOnly}
          onCheckedChange={(bylines_enabled) => onChange({ bylines_enabled })}
        />
      </EditorPanelSection>
      <EditorPanelSection title={t('settings.languagesTitle')}>
        <SwitchField
          id="content-type-localized"
          label={t('settings.translatable')}
          hint={t('settings.translatableHint')}
          checked={draft.is_localized}
          disabled={readOnly}
          onCheckedChange={(is_localized) => onChange({ is_localized })}
        />
        <Field
          id="content-type-preview-path"
          label={t('settings.previewPath')}
          hint={t('settings.previewPathHint', {
            placeholders: PREVIEW_PLACEHOLDERS.join(', '),
          })}
        >
          <Input
            id="content-type-preview-path"
            value={draft.preview_path}
            className="font-mono text-sm"
            placeholder="/blog/{slug}"
            autoComplete="off"
            spellCheck={false}
            onChange={(event) => onChange({ preview_path: event.target.value })}
            aria-describedby={fieldDescribedBy(
              'content-type-preview-path',
              true,
            )}
          />
        </Field>
      </EditorPanelSection>
    </fieldset>
  );
}

function EntryFieldSelect({
  id,
  label,
  hint,
  value,
  fields,
  error,
  readOnly,
  onChange,
}: {
  id: string;
  label: string;
  hint: string;
  value: string;
  fields: ContentTypeDraft['fields'];
  error?: string;
  readOnly: boolean;
  onChange: (value: string) => void;
}) {
  const { t } = useTranslation('contentTypes');
  const known = fields.some((field) => field.key === value);
  return (
    <Field id={id} label={label} hint={hint} error={error}>
      <Select
        value={known ? value : NO_FIELD}
        disabled={readOnly}
        onValueChange={(next) => onChange(next === NO_FIELD ? '' : next)}
      >
        <SelectTrigger
          id={id}
          className="w-full"
          aria-invalid={error ? true : undefined}
          aria-describedby={fieldDescribedBy(id, true, error)}
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {!known && (
            <SelectItem value={NO_FIELD} disabled>
              {value
                ? t('settings.missingField', { key: value })
                : t('settings.chooseTextField')}
            </SelectItem>
          )}
          {fields.map((field) => (
            <SelectItem key={field.key} value={field.key}>
              {field.label.trim() || field.key}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </Field>
  );
}

function TaxonomyBindings({
  draft,
  taxonomies,
  loading,
  readOnly,
  onChange,
}: {
  draft: ContentTypeDraft;
  taxonomies: TaxonomyDefinition[];
  loading: boolean;
  readOnly: boolean;
  onChange: (bindings: ContentTypeDraft['taxonomies']) => void;
}) {
  const { t } = useTranslation('contentTypes');
  if (loading) {
    return (
      <p className="text-sm text-muted-foreground">
        {t('settings.loadingTaxonomies')}
      </p>
    );
  }
  if (taxonomies.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        <Trans
          t={t}
          i18nKey="settings.noTaxonomies"
          components={{
            anchor: (
              <Link
                to="/taxonomies"
                className="font-medium text-foreground underline-offset-4 hover:underline"
              />
            ),
          }}
        />
      </p>
    );
  }

  const update = (
    key: string,
    patch: Partial<ContentTypeDraft['taxonomies'][number]>,
  ) =>
    onChange(
      draft.taxonomies.map((binding) =>
        binding.taxonomy_key === key ? { ...binding, ...patch } : binding,
      ),
    );

  return (
    <ul className="space-y-3">
      {taxonomies.map((taxonomy) => {
        const binding = draft.taxonomies.find(
          (item) => item.taxonomy_key === taxonomy.key,
        );
        const id = `content-type-taxonomy-${taxonomy.key}`;
        return (
          <li key={taxonomy.id} className="space-y-2">
            <div className="flex items-center gap-2.5">
              <Checkbox
                id={id}
                checked={Boolean(binding)}
                disabled={readOnly}
                onCheckedChange={(checked) =>
                  onChange(
                    checked === true
                      ? [
                          ...draft.taxonomies,
                          {
                            taxonomy_key: taxonomy.key,
                            is_required: false,
                            is_multiple: true,
                          },
                        ]
                      : draft.taxonomies.filter(
                          (item) => item.taxonomy_key !== taxonomy.key,
                        ),
                  )
                }
              />
              <Label htmlFor={id} className="min-w-0 flex-1 font-normal">
                <span className="truncate">{taxonomy.name}</span>
                <span className="ml-auto font-mono text-xs text-muted-foreground">
                  {taxonomy.key}
                </span>
              </Label>
            </div>
            {binding && (
              <div className="flex flex-wrap gap-x-4 gap-y-2 pl-[1.625rem]">
                <BindingOption
                  id={`${id}-required`}
                  label={t('builder.required')}
                  checked={binding.is_required}
                  readOnly={readOnly}
                  onChange={(is_required) =>
                    update(taxonomy.key, { is_required })
                  }
                />
                <BindingOption
                  id={`${id}-multiple`}
                  label={t('settings.severalTerms')}
                  checked={binding.is_multiple}
                  readOnly={readOnly}
                  onChange={(is_multiple) =>
                    update(taxonomy.key, { is_multiple })
                  }
                />
              </div>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function BindingOption({
  id,
  label,
  checked,
  readOnly,
  onChange,
}: {
  id: string;
  label: string;
  checked: boolean;
  readOnly: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <div className="flex items-center gap-2">
      <Checkbox
        id={id}
        checked={checked}
        disabled={readOnly}
        onCheckedChange={(value) => onChange(value === true)}
      />
      <Label htmlFor={id} className="text-xs font-normal text-muted-foreground">
        {label}
      </Label>
    </div>
  );
}
