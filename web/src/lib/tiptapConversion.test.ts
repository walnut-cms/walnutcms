import { Editor } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import { describe, expect, it } from 'vitest';
import {
  draftBlocksToTipTapDoc,
  EDITOR_HEADING_LEVELS,
  markdownToTipTapDoc,
  parseInlineMarkdown,
  plainTextToTipTapDoc,
} from './tiptapConversion';

describe('parseInlineMarkdown', () => {
  it('preserves intraword and unmatched underscores', () => {
    expect(parseInlineMarkdown('Use user_id and trailing_')).toEqual([
      { type: 'text', text: 'Use user_id and trailing_' },
    ]);
  });

  it('still converts valid underscore emphasis', () => {
    expect(parseInlineMarkdown('Use _care_ here')).toEqual([
      { type: 'text', text: 'Use ' },
      { type: 'text', text: 'care', marks: [{ type: 'italic' }] },
      { type: 'text', text: ' here' },
    ]);
  });

  it('converts double and triple underscore runs without touching intraword runs', () => {
    expect(parseInlineMarkdown('__bold__ ___both___ user__id')).toEqual([
      { type: 'text', text: 'bold', marks: [{ type: 'bold' }] },
      { type: 'text', text: ' ' },
      {
        type: 'text',
        text: 'both',
        marks: [{ type: 'bold' }, { type: 'italic' }],
      },
      { type: 'text', text: ' user__id' },
    ]);
  });

  it('keeps underscores literal inside code spans', () => {
    expect(parseInlineMarkdown('Use `user_id`')).toEqual([
      { type: 'text', text: 'Use ' },
      { type: 'text', text: 'user_id', marks: [{ type: 'code' }] },
    ]);
  });

  it('matches complete multi-backtick runs and preserves inner backticks', () => {
    expect(parseInlineMarkdown('Use ``a `code` value`` here')).toEqual([
      { type: 'text', text: 'Use ' },
      {
        type: 'text',
        text: 'a `code` value',
        marks: [{ type: 'code' }],
      },
      { type: 'text', text: ' here' },
    ]);
  });

  it('preserves an unmatched multi-backtick run', () => {
    const input = 'Keep `` unmatched';
    expect(parseInlineMarkdown(input)).toEqual([{ type: 'text', text: input }]);
  });

  it('unescapes literal Markdown punctuation without applying marks', () => {
    expect(
      parseInlineMarkdown(
        'Type \\*bold\\*, \\_underlined\\_, and \\`code\\` literally',
      ),
    ).toEqual([
      {
        type: 'text',
        text: 'Type *bold*, _underlined_, and `code` literally',
      },
    ]);
  });

  it('keeps escapes literal inside code spans', () => {
    expect(parseInlineMarkdown('Use `\\*value\\*`')).toEqual([
      { type: 'text', text: 'Use ' },
      { type: 'text', text: '\\*value\\*', marks: [{ type: 'code' }] },
    ]);
  });

  it('honors escaped strike runs and backslash parity', () => {
    expect(
      parseInlineMarkdown(String.raw`Keep \~~strike\~~ and \\*care*`),
    ).toEqual([
      { type: 'text', text: 'Keep ~~strike~~ and \\' },
      { type: 'text', text: 'care', marks: [{ type: 'italic' }] },
    ]);
  });

  it('handles Unicode symbols at emphasis boundaries', () => {
    expect(parseInlineMarkdown('_🔥_')).toEqual([
      { type: 'text', text: '🔥', marks: [{ type: 'italic' }] },
    ]);
  });

  it('keeps outer emphasis active across nested emphasis syntax', () => {
    expect(parseInlineMarkdown('*outer _inner_ outer*')).toEqual([
      { type: 'text', text: 'outer ', marks: [{ type: 'italic' }] },
      { type: 'text', text: 'inner', marks: [{ type: 'italic' }] },
      { type: 'text', text: ' outer', marks: [{ type: 'italic' }] },
    ]);
  });

  it('preserves outer and label marks on balanced links', () => {
    expect(
      parseInlineMarkdown('**[read _docs_](https://example.com/a_(b))**'),
    ).toEqual([
      {
        type: 'text',
        text: 'read ',
        marks: [
          { type: 'bold' },
          {
            type: 'link',
            attrs: { href: 'https://example.com/a_(b)' },
          },
        ],
      },
      {
        type: 'text',
        text: 'docs',
        marks: [
          { type: 'bold' },
          { type: 'italic' },
          {
            type: 'link',
            attrs: { href: 'https://example.com/a_(b)' },
          },
        ],
      },
    ]);
  });

  it('does not let delimiters in link destinations consume outer marks', () => {
    expect(
      parseInlineMarkdown('*[read](https://example.com/a*b) after*'),
    ).toEqual([
      {
        type: 'text',
        text: 'read',
        marks: [
          { type: 'italic' },
          {
            type: 'link',
            attrs: { href: 'https://example.com/a*b' },
          },
        ],
      },
      { type: 'text', text: ' after', marks: [{ type: 'italic' }] },
    ]);
  });

  it('keeps escaped and malformed link syntax literal', () => {
    expect(
      parseInlineMarkdown(
        String.raw`Use \[label](https://example.com) and [broken](https://example.com`,
      ),
    ).toEqual([
      {
        type: 'text',
        text: 'Use [label](https://example.com) and [broken](https://example.com',
      },
    ]);
  });

  it('drops unsafe link marks without dropping formatted label text', () => {
    expect(parseInlineMarkdown('[**click**](javascript:alert(1))')).toEqual([
      { type: 'text', text: 'click', marks: [{ type: 'bold' }] },
    ]);
  });

  it.each([
    'Use * as a wildcard',
    'Keep ** unmatched',
    'Keep ~~ unmatched',
    'Keep ` unmatched',
  ])('preserves unmatched delimiters in %s', (input) => {
    expect(parseInlineMarkdown(input)).toEqual([{ type: 'text', text: input }]);
  });

  it('does not pair an invalid opener with later valid emphasis', () => {
    expect(parseInlineMarkdown('Use * as a wildcard, then *care*')).toEqual([
      { type: 'text', text: 'Use * as a wildcard, then ' },
      { type: 'text', text: 'care', marks: [{ type: 'italic' }] },
    ]);
  });

  it('still converts paired asterisk, strike, and code delimiters', () => {
    expect(parseInlineMarkdown('*one* **two** ~~three~~ `four`')).toEqual([
      { type: 'text', text: 'one', marks: [{ type: 'italic' }] },
      { type: 'text', text: ' ' },
      { type: 'text', text: 'two', marks: [{ type: 'bold' }] },
      { type: 'text', text: ' ' },
      { type: 'text', text: 'three', marks: [{ type: 'strike' }] },
      { type: 'text', text: ' ' },
      { type: 'text', text: 'four', marks: [{ type: 'code' }] },
    ]);
  });
});

describe('markdownToTipTapDoc', () => {
  it('matches fenced code blocks by marker and minimum fence length', () => {
    expect(
      markdownToTipTapDoc(
        '````ts\n```\nconst value = 1\n````\n\n~~~\nplain\n~~~',
      ),
    ).toEqual({
      type: 'doc',
      content: [
        {
          type: 'codeBlock',
          content: [{ type: 'text', text: '```\nconst value = 1' }],
        },
        {
          type: 'codeBlock',
          content: [{ type: 'text', text: 'plain' }],
        },
      ],
    });
  });

  it('does not close a fence that has trailing non-whitespace text', () => {
    expect(markdownToTipTapDoc('```\nfirst\n``` still code\n```')).toEqual({
      type: 'doc',
      content: [
        {
          type: 'codeBlock',
          content: [{ type: 'text', text: 'first\n``` still code' }],
        },
      ],
    });
  });

  it('recognizes spaced rules and preserves ordered-list starts', () => {
    expect(markdownToTipTapDoc('* * *\n\n3. three\n4. four')).toEqual({
      type: 'doc',
      content: [
        { type: 'horizontalRule' },
        {
          type: 'orderedList',
          attrs: { start: 3 },
          content: [
            {
              type: 'listItem',
              content: [
                {
                  type: 'paragraph',
                  content: [{ type: 'text', text: 'three' }],
                },
              ],
            },
            {
              type: 'listItem',
              content: [
                {
                  type: 'paragraph',
                  content: [{ type: 'text', text: 'four' }],
                },
              ],
            },
          ],
        },
      ],
    });
  });

  it('keeps every Markdown heading level the editor supports', () => {
    expect(markdownToTipTapDoc('###### Deep heading')).toEqual({
      type: 'doc',
      content: [
        {
          type: 'heading',
          attrs: { level: 6 },
          content: [{ type: 'text', text: 'Deep heading' }],
        },
      ],
    });
  });
});

describe('plainTextToTipTapDoc', () => {
  it('normalizes line endings and folds single newlines within paragraphs', () => {
    expect(plainTextToTipTapDoc('first\r\nsecond\r\n\r\nthird')).toEqual({
      type: 'doc',
      content: [
        {
          type: 'paragraph',
          content: [{ type: 'text', text: 'first second' }],
        },
        {
          type: 'paragraph',
          content: [{ type: 'text', text: 'third' }],
        },
      ],
    });
  });
});

describe('draftBlocksToTipTapDoc', () => {
  it('clamps heading levels and skips empty bullet lists', () => {
    expect(
      draftBlocksToTipTapDoc([
        { type: 'heading', level: 99, text: 'Heading' },
        { type: 'bullet_list', items: [] },
        { type: 'paragraph', text: 'Body' },
      ]),
    ).toEqual({
      type: 'doc',
      content: [
        {
          type: 'heading',
          attrs: { level: 6 },
          content: [{ type: 'text', text: 'Heading' }],
        },
        {
          type: 'paragraph',
          content: [{ type: 'text', text: 'Body' }],
        },
      ],
    });
  });
});

describe('editor schema compatibility', () => {
  it('only emits nodes and attributes accepted by the configured editor', () => {
    const editor = new Editor({
      extensions: [
        StarterKit.configure({
          heading: { levels: [...EDITOR_HEADING_LEVELS] },
        }),
      ],
    });
    const documents = [
      markdownToTipTapDoc(
        '###### Heading\n\n3. **linked [text](https://example.com/a_(b))**\n\n```\ncode\n```',
      ),
      plainTextToTipTapDoc('One\nline\n\nTwo'),
      draftBlocksToTipTapDoc([
        { type: 'heading', level: 9, text: 'Heading' },
        { type: 'bullet_list', items: ['One', 'Two'] },
      ]),
    ];

    for (const document of documents) {
      expect(() => editor.schema.nodeFromJSON(document)).not.toThrow();
    }
    editor.destroy();
  });
});
