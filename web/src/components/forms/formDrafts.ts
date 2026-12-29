import { i18n } from '@/i18n';
import type {
  FormField,
  FormFieldOption,
  FormFieldType,
  FormSchema,
} from '@/lib/api';
import { isMachineKey, MAX_KEY_LENGTH } from '@/lib/machineKey';

/** Form field types; `label` reads the catalog, so it follows the UI language. */
export const FIELD_TYPES: { value: FormFieldType; label: string }[] = (
  [
    'text',
    'textarea',
    'email',
    'phone',
    'number',
    'select',
    'checkbox',
    'date',
  ] as const
).map((value) => ({
  value,
  get label() {
    return i18n.t(`forms:fieldTypes.${value}`);
  },
}));

export const PLACEHOLDER_TYPES: FormFieldType[] = [
  'text',
  'textarea',
  'email',
  'phone',
  'number',
];

/** Matches the length the server cuts a generated form slug to. */
const MAX_SLUG_LENGTH = 50;

export interface OptionDraft extends FormFieldOption {
  _id: string;
  _valueEdited: boolean;
}

export interface FieldDraft extends Omit<FormField, 'options'> {
  _id: string;
  _keyEdited: boolean;
  /** Whether the row shows its inputs or only its one-line summary. */
  _expanded: boolean;
  options: OptionDraft[];
}

/**
 * The slug the server gives a form created without one (`generateFormSlug` in
 * `internal/handlers/admin/forms.go`), so the endpoint preview is accurate.
 */
export function formSlugFromName(name: string): string {
  let slug = '';
  for (const char of name) {
    if (/[a-z0-9]/.test(char)) {
      slug += char;
    } else if (/[A-Z]/.test(char)) {
      slug += char.toLowerCase();
    } else if (
      (char === ' ' || char === '-' || char === '_') &&
      slug.length > 0 &&
      !slug.endsWith('-')
    ) {
      slug += '-';
    }
  }
  slug = slug.slice(0, MAX_SLUG_LENGTH).replace(/-$/, '');
  return slug || 'form';
}

/**
 * Keeps a typed slug usable in a URL: lowercase letters, numbers, and single
 * hyphens. Trailing hyphens stay while typing and are trimmed on save.
 */
export function sanitizeSlugInput(value: string): string {
  return value
    .toLowerCase()
    .replace(/[\s_]+/g, '-')
    .replace(/[^a-z0-9-]/g, '')
    .replace(/-{2,}/g, '-')
    .replace(/^-+/, '')
    .slice(0, MAX_SLUG_LENGTH);
}

export function newOptionDraft(): OptionDraft {
  return {
    _id: crypto.randomUUID(),
    _valueEdited: false,
    label: '',
    value: '',
  };
}

export function newFieldDraft(): FieldDraft {
  return {
    _id: crypto.randomUUID(),
    _keyEdited: false,
    _expanded: true,
    key: '',
    label: '',
    type: 'text',
    required: false,
    options: [],
  };
}

export function toFieldDrafts(fields: FormField[]): FieldDraft[] {
  return fields.map((field) => ({
    ...field,
    _id: crypto.randomUUID(),
    _keyEdited: true,
    // Saved fields start closed so the list reads as an outline.
    _expanded: false,
    options: (field.options ?? []).map((option) => ({
      ...option,
      _id: crypto.randomUUID(),
      _valueEdited: true,
    })),
  }));
}

/** The fields on screen as the server stores them. */
export function toFormSchema(fields: FieldDraft[]): FormSchema {
  return {
    fields: fields.map((field) => ({
      key: field.key,
      label: field.label.trim(),
      type: field.type,
      required: field.required || undefined,
      placeholder: field.placeholder?.trim() || undefined,
      options:
        field.type === 'select'
          ? field.options.map(({ label, value }) => ({
              label: label.trim(),
              value: value.trim(),
            }))
          : undefined,
    })),
  };
}

export interface FieldErrors {
  label?: string;
  key?: string;
  options?: string;
}

/**
 * Checks every field the way the server will. `byField` holds the message to
 * show beside each input; `summary` is the first problem, for a toast.
 */
export function validateFieldDrafts(fields: FieldDraft[]): {
  byField: Record<string, FieldErrors>;
  summary: string | null;
} {
  const t = i18n.getFixedT(null, 'forms', 'validation');
  const byField: Record<string, FieldErrors> = {};
  let summary: string | null = fields.length === 0 ? t('noFields') : null;
  const report = (
    field: FieldDraft,
    part: keyof FieldErrors,
    message: string,
    toastMessage: string,
  ) => {
    byField[field._id] = { ...byField[field._id], [part]: message };
    summary ??= toastMessage;
  };

  const keyCounts = new Map<string, number>();
  for (const field of fields) {
    keyCounts.set(field.key, (keyCounts.get(field.key) ?? 0) + 1);
  }

  for (const field of fields) {
    if (!field.label.trim()) {
      report(field, 'label', t('label'), t('labelSummary'));
    }

    if (!isMachineKey(field.key)) {
      report(
        field,
        'key',
        t('keyFormat'),
        t('keyFormatSummary', { key: field.key || t('emptyKey') }),
      );
    } else if (field.key.length > MAX_KEY_LENGTH) {
      report(
        field,
        'key',
        t('keyLength', { count: MAX_KEY_LENGTH }),
        t('keyLengthSummary', { key: field.key, count: MAX_KEY_LENGTH }),
      );
    } else if ((keyCounts.get(field.key) ?? 0) > 1) {
      report(
        field,
        'key',
        t('keyDuplicate'),
        t('keyDuplicateSummary', { key: field.key }),
      );
    }

    if (field.type !== 'select') continue;
    if (field.options.length === 0) {
      report(
        field,
        'options',
        t('noOptions'),
        t('noOptionsSummary', { label: field.label }),
      );
      continue;
    }
    const values = new Set<string>();
    for (const option of field.options) {
      if (!option.label.trim() || !option.value.trim()) {
        report(
          field,
          'options',
          t('optionIncomplete'),
          t('optionIncompleteSummary', { label: field.label }),
        );
        break;
      }
      if (values.has(option.value)) {
        report(
          field,
          'options',
          t('optionDuplicate'),
          t('optionDuplicateSummary', {
            label: field.label,
            value: option.value,
          }),
        );
        break;
      }
      values.add(option.value);
    }
  }

  return { byField, summary };
}
