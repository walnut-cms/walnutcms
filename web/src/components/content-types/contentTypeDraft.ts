import { normalizeSchema } from '@/components/editor/document';
import { i18n } from '@/i18n';
import {
  bindingTaxonomyKey,
  type ContentBlock,
  type ContentField,
  type ContentOption,
  type ContentType,
} from '@/lib/api';
import { getDraftKey, withDraftKey } from '@/lib/draftKey';
import { isMachineKey } from '@/lib/machineKey';

export type FieldType = ContentField['type'];

const FIELD_TYPE_VALUES = [
  'text',
  'textarea',
  'rich_text',
  'number',
  'boolean',
  'date',
  'datetime',
  'select',
  'media',
  'reference',
  'block_list',
  'json',
] as const satisfies readonly FieldType[];

/** The field types a content type can use. Labels follow the dashboard language. */
export const FIELD_TYPES: {
  value: FieldType;
  label: string;
  description: string;
}[] = FIELD_TYPE_VALUES.map((value) => ({
  value,
  get label() {
    return i18n.t(`contentTypes:fieldTypes.${value}.label`);
  },
  get description() {
    return i18n.t(`contentTypes:fieldTypes.${value}.description`);
  },
}));

export function fieldTypeInfo(type: FieldType) {
  return (
    FIELD_TYPES.find((item) => item.value === type) ?? {
      value: type,
      label: type,
      description: '',
    }
  );
}

/** Types that can hold a list of values instead of one. */
const MULTIPLE_TYPES: FieldType[] = [
  'text',
  'number',
  'date',
  'datetime',
  'select',
  'media',
  'reference',
];

/** Whether "multiple values" is offered; a field already set keeps it. */
export function canHoldMultiple(field: ContentField): boolean {
  return MULTIPLE_TYPES.includes(field.type) || Boolean(field.multiple);
}

/** Types whose rules (length, bounds, pattern) or default can be set. */
export const TEXT_RULE_TYPES: FieldType[] = ['text', 'textarea'];
const DEFAULT_VALUE_TYPES: FieldType[] = [
  'text',
  'textarea',
  'number',
  'boolean',
  'select',
];

/** Whether the field has rules or a default to set, besides help text. */
export function fieldHasRuleSettings(field: ContentField): boolean {
  if (TEXT_RULE_TYPES.includes(field.type) || field.type === 'number') {
    return true;
  }
  return !field.multiple && DEFAULT_VALUE_TYPES.includes(field.type);
}

/** Whether any rule, default, or help text is set on the field. */
export function fieldHasRules(field: ContentField): boolean {
  return (
    Boolean(field.help_text) ||
    Boolean(field.pattern) ||
    field.default_value !== undefined ||
    field.min !== undefined ||
    field.max !== undefined ||
    field.min_length !== undefined ||
    field.max_length !== undefined
  );
}

/**
 * An entry takes its title and slug from a field holding one string, so only
 * single text fields can be chosen for them.
 */
export function canNameEntries(field: ContentField): boolean {
  return (
    (field.type === 'text' || field.type === 'textarea') && !field.multiple
  );
}

export const newField = (): ContentField =>
  withDraftKey({
    key: '',
    label: '',
    type: 'text',
    required: false,
    multiple: false,
  });

export const newOption = (): ContentOption =>
  withDraftKey({ label: '', value: '' });

export const newBlock = (): ContentBlock =>
  withDraftKey({ key: '', label: '', fields: [] });

/**
 * The field after its type changes. Settings that belong to the old type are
 * dropped; the key, label, help text, and required flag carry over.
 */
export function withFieldType(field: ContentField, type: FieldType) {
  const next: ContentField = {
    ...field,
    type,
    multiple: MULTIPLE_TYPES.includes(type) ? field.multiple : false,
    options: type === 'select' ? [newOption()] : undefined,
    allowed_types: type === 'reference' ? [] : undefined,
    blocks: type === 'block_list' ? [newBlock()] : undefined,
    default_value: undefined,
    min: undefined,
    max: undefined,
    min_length: undefined,
    max_length: undefined,
    pattern: undefined,
  };
  return next;
}

/** Adds stable draft keys to a saved field and everything nested in it. */
function toDraftField(field: ContentField): ContentField {
  return withDraftKey({
    ...field,
    options: field.options?.map((option) => withDraftKey({ ...option })),
    blocks: field.blocks?.map((block) =>
      withDraftKey({
        ...block,
        fields: (block.fields || []).map(toDraftField),
      }),
    ),
  });
}

/** A copy with fresh draft keys, for duplicating a field. */
export function copyField(field: ContentField): ContentField {
  return toDraftField(structuredClone(field));
}

export type TaxonomyBindingDraft = {
  taxonomy_key: string;
  is_required: boolean;
  is_multiple: boolean;
};

export type ContentTypeDraft = {
  key: string;
  name: string;
  description: string;
  title_field: string;
  slug_field: string;
  is_public: boolean;
  is_single: boolean;
  bylines_enabled: boolean;
  is_localized: boolean;
  /** Frontend path with {slug}, {id}, {locale} and {type}; empty turns preview off. */
  preview_path: string;
  workflow_key: string;
  fields: ContentField[];
  taxonomies: TaxonomyBindingDraft[];
};

export const DEFAULT_WORKFLOW_KEY = 'editorial_default';

export function newContentTypeDraft(workflowKey: string): ContentTypeDraft {
  return {
    key: '',
    name: '',
    description: '',
    title_field: 'title',
    slug_field: 'title',
    is_public: true,
    is_single: false,
    bylines_enabled: false,
    is_localized: false,
    preview_path: '',
    workflow_key: workflowKey,
    fields: [
      withDraftKey({
        key: 'title',
        label: i18n.t('contentTypes:draft.titleField'),
        type: 'text',
        required: true,
      }),
    ],
    taxonomies: [],
  };
}

export function contentTypeToDraft(contentType: ContentType): ContentTypeDraft {
  return {
    key: contentType.key,
    name: contentType.name,
    description: contentType.description || '',
    title_field: contentType.title_field,
    slug_field: contentType.slug_field || contentType.title_field,
    is_public: contentType.is_public,
    is_single: Boolean(contentType.is_single),
    bylines_enabled: Boolean(contentType.bylines_enabled),
    is_localized: Boolean(contentType.is_localized),
    preview_path: contentType.preview_path || '',
    workflow_key: contentType.workflow?.key || DEFAULT_WORKFLOW_KEY,
    fields: normalizeSchema(contentType.schema).fields.map(toDraftField),
    taxonomies: (contentType.taxonomies || []).map((binding) => ({
      taxonomy_key: bindingTaxonomyKey(binding),
      is_required: Boolean(binding.is_required),
      is_multiple: binding.is_multiple !== false,
    })),
  };
}

/**
 * Whether a top-level field can hold one value for every language: only on
 * a translatable type, and never the fields entries take their title and
 * slug from, which differ per language.
 */
export function canShareField(
  field: ContentField,
  draft: Pick<ContentTypeDraft, 'is_localized' | 'title_field' | 'slug_field'>,
): boolean {
  return (
    draft.is_localized &&
    field.key !== draft.title_field &&
    field.key !== (draft.slug_field || draft.title_field)
  );
}

/** The field as the schema stores it, without settings of other types. */
function toSchemaField(field: ContentField): ContentField {
  const { options, allowed_types, blocks, shared: _shared, ...rest } = field;
  return {
    ...rest,
    key: field.key.trim(),
    label: field.label.trim(),
    ...(field.type === 'select' && {
      options: (options || []).map((option) => ({
        label: option.label.trim(),
        value: option.value.trim(),
      })),
    }),
    ...(field.type === 'reference' &&
      allowed_types?.length && { allowed_types }),
    ...(field.type === 'block_list' && {
      blocks: (blocks || []).map((block) => ({
        key: block.key.trim(),
        label: block.label.trim(),
        fields: (block.fields || []).map(toSchemaField),
      })),
    }),
  };
}

export function draftToPayload(draft: ContentTypeDraft) {
  return {
    key: draft.key.trim(),
    name: draft.name.trim(),
    description: draft.description.trim(),
    // Only top-level fields can be shared, and only where canShareField
    // allows; a flag left over from an earlier choice is dropped.
    schema: {
      fields: draft.fields.map((field) => ({
        ...toSchemaField(field),
        ...(field.shared && canShareField(field, draft) && { shared: true }),
      })),
    },
    title_field: draft.title_field,
    slug_field: draft.slug_field || draft.title_field,
    is_public: draft.is_public,
    is_single: draft.is_single,
    bylines_enabled: draft.bylines_enabled,
    is_localized: draft.is_localized,
    preview_path: draft.preview_path.trim(),
    workflow_key: draft.workflow_key,
    taxonomies: draft.taxonomies.map((binding, position) => ({
      ...binding,
      position,
    })),
  };
}

export type ItemErrors = {
  label?: string;
  key?: string;
  options?: string;
  blocks?: string;
  rules?: string;
};

export type DraftErrors = {
  name?: string;
  key?: string;
  titleField?: string;
  slugField?: string;
  fields?: string;
  /** Problems of each field and block, by draft key. */
  items: Record<string, ItemErrors>;
  /** Draft keys of every field and block that holds or contains a problem. */
  open: string[];
  /** The first problem, for a toast. */
  summary: string | null;
};

/**
 * Checks the draft the way the server will, so problems can be shown beside
 * their inputs before saving. The server stays the authority.
 */
export function validateContentTypeDraft(
  draft: ContentTypeDraft,
  { isNew, takenKeys }: { isNew: boolean; takenKeys: Set<string> },
): DraftErrors {
  const t = i18n.t;
  const keyRule = t('contentTypes:validation.keyRule');
  const errors: DraftErrors = { items: {}, open: [], summary: null };
  const open = new Set<string>();
  const note = (message: string) => {
    errors.summary ??= message;
  };

  if (!draft.name.trim()) {
    errors.name = t('contentTypes:validation.name');
    note(t('contentTypes:validation.nameSummary'));
  }
  if (isNew) {
    const key = draft.key.trim();
    if (!isMachineKey(key)) {
      errors.key = keyRule;
      note(t('contentTypes:validation.keySummary'));
    } else if (takenKeys.has(key)) {
      errors.key = t('contentTypes:validation.keyTaken');
      note(t('contentTypes:validation.keyTakenSummary', { key }));
    }
  }

  const report = (
    item: object,
    ancestors: string[],
    part: keyof ItemErrors,
    message: string,
    summary: string,
  ) => {
    const draftKey = getDraftKey(item);
    errors.items[draftKey] = { ...errors.items[draftKey], [part]: message };
    open.add(draftKey);
    for (const ancestor of ancestors) open.add(ancestor);
    note(summary);
  };

  const checkFields = (fields: ContentField[], ancestors: string[]) => {
    const counts = new Map<string, number>();
    for (const field of fields) {
      counts.set(field.key, (counts.get(field.key) ?? 0) + 1);
    }

    for (const field of fields) {
      const name =
        field.label.trim() || field.key || t('contentTypes:validation.aField');
      if (!field.label.trim()) {
        report(
          field,
          ancestors,
          'label',
          t('contentTypes:validation.label'),
          t('contentTypes:validation.fieldLabelSummary'),
        );
      }
      if (!isMachineKey(field.key)) {
        report(
          field,
          ancestors,
          'key',
          keyRule,
          t('contentTypes:validation.itemKeySummary', { name }),
        );
      } else if ((counts.get(field.key) ?? 0) > 1) {
        report(
          field,
          ancestors,
          'key',
          t('contentTypes:validation.fieldKeyTaken'),
          t('contentTypes:validation.fieldKeyTakenSummary', {
            key: field.key,
          }),
        );
      }

      if (field.type === 'select') {
        const options = field.options || [];
        const values = new Set<string>();
        let problem: string | null =
          options.length === 0 ? t('contentTypes:validation.noOptions') : null;
        for (const option of options) {
          if (problem) break;
          if (!option.label.trim() || !option.value.trim()) {
            problem = t('contentTypes:validation.optionIncomplete');
          } else if (values.has(option.value.trim())) {
            problem = t('contentTypes:validation.optionDuplicate', {
              value: option.value.trim(),
            });
          }
          values.add(option.value.trim());
        }
        if (problem) {
          report(
            field,
            ancestors,
            'options',
            problem,
            t('contentTypes:validation.itemProblem', { name, problem }),
          );
        }
      }

      const ruleProblem = fieldRuleProblem(field);
      if (ruleProblem) {
        report(
          field,
          ancestors,
          'rules',
          ruleProblem,
          t('contentTypes:validation.itemProblem', {
            name,
            problem: ruleProblem,
          }),
        );
      }

      if (field.type === 'block_list') {
        const blocks = field.blocks || [];
        const fieldKey = getDraftKey(field);
        if (blocks.length === 0) {
          report(
            field,
            ancestors,
            'blocks',
            t('contentTypes:validation.noBlocks'),
            t('contentTypes:validation.noBlocksSummary', { name }),
          );
        }
        const blockCounts = new Map<string, number>();
        for (const block of blocks) {
          blockCounts.set(block.key, (blockCounts.get(block.key) ?? 0) + 1);
        }
        const blockAncestors = [...ancestors, fieldKey];
        for (const block of blocks) {
          const blockName =
            block.label.trim() ||
            block.key ||
            t('contentTypes:validation.aBlock');
          if (!block.label.trim()) {
            report(
              block,
              blockAncestors,
              'label',
              t('contentTypes:validation.label'),
              t('contentTypes:validation.blockLabelSummary'),
            );
          }
          if (!isMachineKey(block.key)) {
            report(
              block,
              blockAncestors,
              'key',
              keyRule,
              t('contentTypes:validation.itemKeySummary', { name: blockName }),
            );
          } else if ((blockCounts.get(block.key) ?? 0) > 1) {
            report(
              block,
              blockAncestors,
              'key',
              t('contentTypes:validation.blockKeyTaken'),
              t('contentTypes:validation.blockKeyTakenSummary', {
                key: block.key,
              }),
            );
          }
          checkFields(block.fields || [], [
            ...blockAncestors,
            getDraftKey(block),
          ]);
        }
      }
    }
  };

  if (draft.fields.length === 0) {
    errors.fields = t('contentTypes:validation.noFields');
    note(t('contentTypes:validation.noFieldsSummary'));
  }
  checkFields(draft.fields, []);

  const nameable = new Set(
    draft.fields.filter(canNameEntries).map((field) => field.key),
  );
  if (!nameable.has(draft.title_field)) {
    errors.titleField = t('contentTypes:validation.textField');
    note(t('contentTypes:validation.titleFieldSummary'));
  }
  if (!nameable.has(draft.slug_field)) {
    errors.slugField = t('contentTypes:validation.textField');
    note(t('contentTypes:validation.slugFieldSummary'));
  }

  errors.open = [...open];
  return errors;
}

function fieldRuleProblem(field: ContentField): string | null {
  if (
    field.min !== undefined &&
    field.max !== undefined &&
    field.min > field.max
  ) {
    return i18n.t('contentTypes:validation.minMax');
  }
  if (field.max_length !== undefined && field.max_length < 1) {
    return i18n.t('contentTypes:validation.maxLength');
  }
  if (
    field.min_length !== undefined &&
    field.max_length !== undefined &&
    field.min_length > field.max_length
  ) {
    return i18n.t('contentTypes:validation.minMaxLength');
  }
  return null;
}
