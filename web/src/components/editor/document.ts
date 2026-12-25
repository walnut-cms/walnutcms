import { type ContentField, type ContentSchema } from '@/lib/api';

export const EMPTY_RICH_TEXT = {
  type: 'doc',
  content: [{ type: 'paragraph' }],
} satisfies Record<string, unknown>;

export function normalizeSchema(
  schema: ContentSchema | Record<string, unknown>,
): ContentSchema {
  const typedSchema = schema as ContentSchema;
  return {
    fields: Array.isArray(typedSchema?.fields) ? typedSchema.fields : [],
  };
}

const RICH_TEXT_BLOCK_TYPES = new Set([
  'paragraph',
  'heading',
  'listItem',
  'blockquote',
  'codeBlock',
  'horizontalRule',
]);

/** Flattens a TipTap document to text, ending each block with a newline. */
export function richTextToPlainText(node: unknown): string {
  if (node === null || node === undefined) {
    return '';
  }
  if (typeof node === 'string') {
    return node;
  }
  if (Array.isArray(node)) {
    return node.map(richTextToPlainText).join('');
  }
  if (typeof node === 'object') {
    const typed = node as Record<string, unknown>;
    if (typeof typed.text === 'string') {
      return typed.text;
    }
    const inner = Array.isArray(typed.content)
      ? typed.content.map(richTextToPlainText).join('')
      : '';
    if (
      typeof typed.type === 'string' &&
      RICH_TEXT_BLOCK_TYPES.has(typed.type)
    ) {
      return `${inner}\n`;
    }
    return inner;
  }
  return String(node);
}

/** A field value as plain text, for diffs and side-by-side reviews. */
export function fieldValueToText(value: unknown): string {
  if (value === null || value === undefined) {
    return '';
  }
  if (typeof value === 'string') {
    return value;
  }
  if (typeof value === 'number' || typeof value === 'boolean') {
    return String(value);
  }
  if (
    typeof value === 'object' &&
    !Array.isArray(value) &&
    (value as Record<string, unknown>).type === 'doc'
  ) {
    return richTextToPlainText(value).trim();
  }
  return serializeJSON(value);
}

export function serializeJSON(value: unknown) {
  if (value === undefined || value === null || value === '') {
    return '';
  }
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return '';
  }
}

export function parseMaybeJSON(value: string) {
  if (!value.trim()) {
    return {};
  }
  return JSON.parse(value);
}

/**
 * Default values declared by the given fields, keyed by field key. Used to
 * prefill a new entry and each block added to a block list. The server applies
 * the same defaults to keys a create request leaves out.
 */
export function fieldDefaults(fields: ContentField[]): Record<string, unknown> {
  const defaults: Record<string, unknown> = {};
  for (const field of fields) {
    if (field.default_value !== undefined && field.default_value !== null) {
      defaults[field.key] = field.default_value;
    }
  }
  return defaults;
}

export function buildDocumentForSave(
  schema: ContentSchema,
  document: Record<string, unknown>,
) {
  const nextDocument = { ...document };

  for (const field of schema.fields) {
    if (nextDocument[field.key] !== undefined) {
      continue;
    }

    if (field.type === 'rich_text') {
      nextDocument[field.key] = EMPTY_RICH_TEXT;
      continue;
    }

    if (field.type === 'block_list') {
      nextDocument[field.key] = [];
    }
  }

  return nextDocument;
}
