import { describe, expect, it } from 'vitest';
import type { ContentField } from '@/lib/api';
import { withDraftKey } from '@/lib/draftKey';
import {
  type ContentTypeDraft,
  draftToPayload,
  newContentTypeDraft,
  validateContentTypeDraft,
  withFieldType,
} from './contentTypeDraft';

function draftWith(
  fields: ContentField[],
  patch: Partial<ContentTypeDraft> = {},
): ContentTypeDraft {
  return {
    ...newContentTypeDraft('editorial_default'),
    key: 'event',
    name: 'Event',
    fields,
    ...patch,
  };
}

const field = (patch: Partial<ContentField>): ContentField =>
  withDraftKey({ key: 'title', label: 'Title', type: 'text', ...patch });

describe('validateContentTypeDraft', () => {
  it('accepts a complete draft', () => {
    const result = validateContentTypeDraft(draftWith([field({})]), {
      isNew: true,
      takenKeys: new Set(['article']),
    });
    expect(result.summary).toBeNull();
  });

  it('flags a taken key only for a new type', () => {
    const draft = draftWith([field({})], { key: 'article' });
    expect(
      validateContentTypeDraft(draft, {
        isNew: true,
        takenKeys: new Set(['article']),
      }).key,
    ).toBe('Another content type uses this key.');
    expect(
      validateContentTypeDraft(draft, {
        isNew: false,
        takenKeys: new Set(['article']),
      }).key,
    ).toBeUndefined();
  });

  it('opens the block list and block that hold a nested problem', () => {
    const nested = field({ key: 'Bad Key', label: 'Quote' });
    const block = withDraftKey({
      key: 'quote',
      label: 'Quote',
      fields: [nested],
    });
    const list = field({
      key: 'body',
      label: 'Body',
      type: 'block_list',
      blocks: [block],
    });
    const result = validateContentTypeDraft(draftWith([field({}), list]), {
      isNew: false,
      takenKeys: new Set(),
    });

    expect(Object.keys(result.items)).toHaveLength(1);
    expect(result.open).toHaveLength(3);
    expect(result.summary).toMatch(/lowercase letters/);
  });

  it('requires the title and slug to come from a single text field', () => {
    const result = validateContentTypeDraft(
      draftWith([field({ multiple: true })]),
      { isNew: false, takenKeys: new Set() },
    );
    expect(result.titleField).toBe('Choose a text field.');
    expect(result.slugField).toBe('Choose a text field.');
  });

  it('catches duplicate keys and empty options', () => {
    const result = validateContentTypeDraft(
      draftWith([
        field({}),
        field({ label: 'Again' }),
        field({ key: 'status', label: 'Status', type: 'select', options: [] }),
      ]),
      { isNew: false, takenKeys: new Set() },
    );
    const messages = Object.values(result.items);
    expect(messages).toContainEqual({
      key: 'Another field here uses this key.',
    });
    expect(messages).toContainEqual({ options: 'Add at least one option.' });
  });
});

describe('draftToPayload', () => {
  it('sends only the settings of each field type', () => {
    const changed = withFieldType(
      field({ key: 'status', label: 'Status', type: 'select', options: [] }),
      'number',
    );
    const payload = draftToPayload(
      draftWith([field({ label: '  Title  ' }), changed]),
    );

    const sent = JSON.parse(JSON.stringify(payload.schema.fields));
    expect(sent).toEqual([
      { key: 'title', label: 'Title', type: 'text' },
      { key: 'status', label: 'Status', type: 'number' },
    ]);
  });
});
