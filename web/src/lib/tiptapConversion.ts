import type { AIGenerateResponse } from './api';
import { sanitizeUrl } from './utils';

export type TipTapNode = Record<string, unknown>;

/**
 * Heading levels the rich text editor accepts. Converters clamp to this range
 * so every document they produce stays valid for the editor schema.
 */
export const EDITOR_HEADING_LEVELS = [1, 2, 3, 4, 5, 6] as const;
export type EditorHeadingLevel = (typeof EDITOR_HEADING_LEVELS)[number];
const MAX_HEADING_LEVEL = EDITOR_HEADING_LEVELS.length;

type InlineDelimiter = {
  mark: 'bold' | 'italic' | 'code' | 'strike';
  role: 'open' | 'close';
  length: number;
};

type InlineMark = InlineDelimiter['mark'];

function isMarkdownEscapable(char: string | undefined) {
  return (
    char !== undefined && /^[\x21-\x2f\x3a-\x40\x5b-\x60\x7b-\x7e]$/u.test(char)
  );
}

function isEscaped(input: string, index: number) {
  let backslashes = 0;
  for (
    let cursor = index - 1;
    cursor >= 0 && input[cursor] === '\\';
    cursor -= 1
  ) {
    backslashes += 1;
  }
  return backslashes % 2 === 1;
}

function unescapeMarkdown(input: string) {
  let output = '';
  for (let index = 0; index < input.length; index += 1) {
    if (input[index] === '\\' && isMarkdownEscapable(input[index + 1])) {
      output += input[index + 1];
      index += 1;
    } else {
      output += input[index];
    }
  }
  return output;
}

function codePointBefore(input: string, index: number) {
  if (index <= 0) return undefined;
  const previous = input.charCodeAt(index - 1);
  if (
    previous >= 0xdc00 &&
    previous <= 0xdfff &&
    index >= 2 &&
    input.charCodeAt(index - 2) >= 0xd800 &&
    input.charCodeAt(index - 2) <= 0xdbff
  ) {
    return input.slice(index - 2, index);
  }
  return input[index - 1];
}

function codePointAt(input: string, index: number) {
  if (index >= input.length) return undefined;
  const point = input.codePointAt(index);
  return point === undefined ? undefined : String.fromCodePoint(point);
}

function inlineDelimiterRoles(input: string) {
  const roles = new Map<number, InlineDelimiter>();
  const linkMask = new Uint8Array(input.length);
  const codeMask = new Uint8Array(input.length);
  const codeRuns: Array<{ start: number; length: number }> = [];

  for (let index = 0; index < input.length; index += 1) {
    if (input[index] !== '[') continue;
    const link = parseInlineLink(input, index);
    if (!link) continue;
    linkMask.fill(1, index, link.end);
    index = link.end - 1;
  }

  for (let index = 0; index < input.length; ) {
    if (input[index] !== '`' || linkMask[index] === 1) {
      index += 1;
      continue;
    }
    const start = index;
    while (input[index] === '`') index += 1;
    codeRuns.push({ start, length: index - start });
  }

  const nextMatchingRun = new Array<number>(codeRuns.length).fill(-1);
  const nextRunByLength = new Map<number, number>();
  for (let index = codeRuns.length - 1; index >= 0; index -= 1) {
    nextMatchingRun[index] = nextRunByLength.get(codeRuns[index].length) ?? -1;
    nextRunByLength.set(codeRuns[index].length, index);
  }

  for (let openerIndex = 0; openerIndex < codeRuns.length; openerIndex += 1) {
    const opener = codeRuns[openerIndex];
    if (isEscaped(input, opener.start)) continue;
    const closerIndex = nextMatchingRun[openerIndex];
    if (closerIndex === -1) continue;

    const closer = codeRuns[closerIndex];
    roles.set(opener.start, {
      mark: 'code',
      role: 'open',
      length: opener.length,
    });
    roles.set(closer.start, {
      mark: 'code',
      role: 'close',
      length: closer.length,
    });
    codeMask.fill(
      1,
      opener.start + opener.length,
      closer.start + closer.length,
    );
    openerIndex = closerIndex;
  }

  const isProtected = (index: number) =>
    codeMask[index] === 1 || linkMask[index] === 1;
  const isWhitespace = (char: string | undefined) =>
    char === undefined || /\s/u.test(char);
  const isPunctuation = (char: string | undefined) =>
    char !== undefined && /[\p{P}\p{S}]/u.test(char);
  const candidates = new Map<'bold' | 'italic' | 'strike', number[]>();
  const underscoreCandidates = new Map<'bold' | 'italic', number[]>();
  candidates.set('bold', []);
  candidates.set('italic', []);
  candidates.set('strike', []);
  underscoreCandidates.set('bold', []);
  underscoreCandidates.set('italic', []);

  for (let index = 0; index < input.length; ) {
    if (isProtected(index)) {
      index += 1;
      continue;
    }
    const two = input.slice(index, index + 2);
    if (two === '**' && !isEscaped(input, index)) {
      candidates.get('bold')?.push(index);
      index += 2;
      continue;
    }
    if (two === '~~' && !isEscaped(input, index)) {
      candidates.get('strike')?.push(index);
      index += 2;
      continue;
    }
    if (two === '__' && !isEscaped(input, index)) {
      underscoreCandidates.get('bold')?.push(index);
      index += 2;
      continue;
    }
    if (input[index] === '*' && !isEscaped(input, index)) {
      candidates.get('italic')?.push(index);
    }
    if (input[index] === '_' && !isEscaped(input, index)) {
      underscoreCandidates.get('italic')?.push(index);
    }
    index += 1;
  }

  const pairCandidates = (
    mark: 'bold' | 'italic' | 'strike',
    positions: number[],
    length: number,
    underscoreRules: boolean,
  ) => {
    const openers: number[] = [];
    for (const position of positions) {
      const previous = codePointBefore(input, position);
      const next = codePointAt(input, position + length);
      const previousWhitespace = isWhitespace(previous);
      const nextWhitespace = isWhitespace(next);
      const previousPunctuation = isPunctuation(previous);
      const nextPunctuation = isPunctuation(next);
      const leftFlanking =
        !nextWhitespace &&
        (!nextPunctuation || previousWhitespace || previousPunctuation);
      const rightFlanking =
        !previousWhitespace &&
        (!previousPunctuation || nextWhitespace || nextPunctuation);
      const canOpen = underscoreRules
        ? leftFlanking && (!rightFlanking || previousPunctuation)
        : leftFlanking;
      const canClose = underscoreRules
        ? rightFlanking && (!leftFlanking || nextPunctuation)
        : rightFlanking;

      if (canClose && openers.length > 0) {
        const opener = openers.pop();
        if (opener !== undefined) {
          roles.set(opener, { mark, role: 'open', length });
          roles.set(position, { mark, role: 'close', length });
        }
      } else if (canOpen) {
        openers.push(position);
      }
    }
  };

  for (const [mark, positions] of candidates) {
    pairCandidates(mark, positions, mark === 'italic' ? 1 : 2, false);
  }

  for (const [mark, positions] of underscoreCandidates) {
    pairCandidates(mark, positions, mark === 'italic' ? 1 : 2, true);
  }

  return roles;
}

function parseInlineLink(input: string, start: number) {
  if (input[start] !== '[' || isEscaped(input, start)) return null;

  let labelDepth = 0;
  let labelEnd = -1;
  for (let cursor = start + 1; cursor < input.length; cursor += 1) {
    if (input[cursor] === '\\' && isMarkdownEscapable(input[cursor + 1])) {
      cursor += 1;
      continue;
    }
    if (input[cursor] === '[') {
      labelDepth += 1;
    } else if (input[cursor] === ']') {
      if (labelDepth === 0) {
        labelEnd = cursor;
        break;
      }
      labelDepth -= 1;
    }
  }
  if (labelEnd === -1 || input[labelEnd + 1] !== '(') return null;

  const destinationStart = labelEnd + 2;
  if (input[destinationStart] === '<') {
    for (
      let cursor = destinationStart + 1;
      cursor < input.length;
      cursor += 1
    ) {
      if (input[cursor] === '\\' && isMarkdownEscapable(input[cursor + 1])) {
        cursor += 1;
        continue;
      }
      if (input[cursor] === '\n') return null;
      if (input[cursor] === '>' && input[cursor + 1] === ')') {
        return {
          label: input.slice(start + 1, labelEnd),
          href: unescapeMarkdown(input.slice(destinationStart + 1, cursor)),
          end: cursor + 2,
        };
      }
    }
    return null;
  }

  let parenthesisDepth = 0;
  for (let cursor = destinationStart; cursor < input.length; cursor += 1) {
    if (input[cursor] === '\\' && isMarkdownEscapable(input[cursor + 1])) {
      cursor += 1;
      continue;
    }
    if (/\s/u.test(input[cursor])) return null;
    if (input[cursor] === '(') {
      parenthesisDepth += 1;
    } else if (input[cursor] === ')') {
      if (parenthesisDepth === 0) {
        return {
          label: input.slice(start + 1, labelEnd),
          href: unescapeMarkdown(input.slice(destinationStart, cursor)),
          end: cursor + 1,
        };
      }
      parenthesisDepth -= 1;
    }
  }

  return null;
}

/**
 * Conversions from AI-generated text (markdown or structured draft blocks)
 * into TipTap documents. Shared by the content editor's AI workflows.
 */

export function parseInlineMarkdown(input: string): TipTapNode[] {
  const out: TipTapNode[] = [];
  const markDepth: Partial<Record<InlineMark, number>> = {};
  let buffer = '';
  const delimiterRoles = inlineDelimiterRoles(input);

  const activeMarks = () => {
    const activeMarks: TipTapNode[] = [];
    if (markDepth.bold) activeMarks.push({ type: 'bold' });
    if (markDepth.italic) activeMarks.push({ type: 'italic' });
    if (markDepth.code) activeMarks.push({ type: 'code' });
    if (markDepth.strike) activeMarks.push({ type: 'strike' });
    return activeMarks;
  };

  const flush = () => {
    if (!buffer) return;
    const marks = activeMarks();
    const node: TipTapNode = { type: 'text', text: buffer };
    if (marks.length > 0) node.marks = marks;
    out.push(node);
    buffer = '';
  };

  let i = 0;
  while (i < input.length) {
    const ch = input[i];

    if (markDepth.code && ch !== '`') {
      buffer += ch;
      i += 1;
      continue;
    }

    if (ch === '\\' && isMarkdownEscapable(input[i + 1])) {
      buffer += input[i + 1];
      i += 2;
      continue;
    }

    const delimiter = delimiterRoles.get(i);
    if (delimiter) {
      flush();
      if (delimiter.role === 'open') {
        markDepth[delimiter.mark] = (markDepth[delimiter.mark] ?? 0) + 1;
      } else {
        markDepth[delimiter.mark] = Math.max(
          0,
          (markDepth[delimiter.mark] ?? 0) - 1,
        );
      }
      i += delimiter.length;
      continue;
    }
    if (ch === '[') {
      const link = parseInlineLink(input, i);
      if (link) {
        flush();
        const safeHref = sanitizeUrl(link.href);
        const inheritedMarks = activeMarks();
        for (const labelNode of parseInlineMarkdown(link.label)) {
          const existingMarks = Array.isArray(labelNode.marks)
            ? (labelNode.marks as TipTapNode[])
            : [];
          const combined = [
            ...inheritedMarks,
            ...existingMarks,
            ...(safeHref ? [{ type: 'link', attrs: { href: safeHref } }] : []),
          ];
          const uniqueMarks = combined.filter(
            (mark, index) =>
              combined.findIndex(
                (candidate) => candidate.type === mark.type,
              ) === index,
          );
          out.push({
            ...labelNode,
            ...(uniqueMarks.length > 0 ? { marks: uniqueMarks } : {}),
          });
        }
        i = link.end;
        continue;
      }
    }

    buffer += ch;
    i += 1;
  }
  flush();
  return out;
}

type MarkdownFence = { marker: '`' | '~'; length: number };

function openingFence(line: string): MarkdownFence | null {
  const match = /^ {0,3}(`{3,}|~{3,})(.*)$/u.exec(line);
  if (!match) return null;
  const marker = match[1][0] as MarkdownFence['marker'];
  if (marker === '`' && match[2].includes('`')) return null;
  return { marker, length: match[1].length };
}

function closesFence(line: string, fence: MarkdownFence) {
  const match = /^ {0,3}(`+|~+)[ \t]*$/u.exec(line);
  return (
    match !== null &&
    match[1][0] === fence.marker &&
    match[1].length >= fence.length
  );
}

function isHorizontalRule(line: string) {
  const compact = line.trim().replace(/[ \t]/gu, '');
  return /^(?:-{3,}|\*{3,}|_{3,})$/u.test(compact);
}

export function markdownToTipTapDoc(text: string): TipTapNode {
  const lines = text.replace(/\r\n?/g, '\n').split('\n');
  const blocks: TipTapNode[] = [];
  let i = 0;

  const isBlockStart = (line: string): boolean =>
    /^ {0,3}#{1,6}\s+/.test(line) ||
    /^\s*[-*+]\s+/.test(line) ||
    /^\s*\d+\.\s+/.test(line) ||
    /^ {0,3}>\s?/.test(line) ||
    isHorizontalRule(line) ||
    openingFence(line) !== null;

  while (i < lines.length) {
    const line = lines[i];

    if (line.trim() === '') {
      i += 1;
      continue;
    }

    const fence = openingFence(line);
    if (fence) {
      const buf: string[] = [];
      i += 1;
      while (i < lines.length && !closesFence(lines[i], fence)) {
        buf.push(lines[i]);
        i += 1;
      }
      if (i < lines.length) i += 1;
      blocks.push({
        type: 'codeBlock',
        content: buf.length ? [{ type: 'text', text: buf.join('\n') }] : [],
      });
      continue;
    }

    if (isHorizontalRule(line)) {
      blocks.push({ type: 'horizontalRule' });
      i += 1;
      continue;
    }

    const heading = /^ {0,3}(#{1,6})\s+(.+)$/u.exec(line);
    if (heading) {
      blocks.push({
        type: 'heading',
        attrs: { level: Math.min(MAX_HEADING_LEVEL, heading[1].length) },
        content: parseInlineMarkdown(heading[2].trim()),
      });
      i += 1;
      continue;
    }

    if (/^ {0,3}>\s?/.test(line)) {
      const buf: string[] = [];
      while (i < lines.length && /^ {0,3}>\s?/.test(lines[i])) {
        buf.push(lines[i].replace(/^ {0,3}>\s?/, ''));
        i += 1;
      }
      blocks.push({
        type: 'blockquote',
        content: [
          {
            type: 'paragraph',
            content: parseInlineMarkdown(buf.join(' ').trim()),
          },
        ],
      });
      continue;
    }

    if (/^\s*[-*+]\s+/.test(line)) {
      const items: TipTapNode[] = [];
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        const itemText = lines[i].replace(/^\s*[-*+]\s+/, '');
        items.push({
          type: 'listItem',
          content: [
            { type: 'paragraph', content: parseInlineMarkdown(itemText) },
          ],
        });
        i += 1;
      }
      blocks.push({ type: 'bulletList', content: items });
      continue;
    }

    const orderedStart = /^\s*(\d+)\.\s+/.exec(line);
    if (orderedStart) {
      const items: TipTapNode[] = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        const itemText = lines[i].replace(/^\s*\d+\.\s+/, '');
        items.push({
          type: 'listItem',
          content: [
            { type: 'paragraph', content: parseInlineMarkdown(itemText) },
          ],
        });
        i += 1;
      }
      blocks.push({
        type: 'orderedList',
        attrs: { start: Number(orderedStart[1]) },
        content: items,
      });
      continue;
    }

    const buf: string[] = [line];
    i += 1;
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !isBlockStart(lines[i])
    ) {
      buf.push(lines[i]);
      i += 1;
    }
    blocks.push({
      type: 'paragraph',
      content: parseInlineMarkdown(buf.join(' ')),
    });
  }

  return {
    type: 'doc',
    content: blocks.length > 0 ? blocks : [{ type: 'paragraph' }],
  };
}

export function plainTextToTipTapDoc(text: string): Record<string, unknown> {
  const paragraphs = text
    .replace(/\r\n?/g, '\n')
    .split(/\n{2,}/)
    .map((paragraph) => paragraph.replace(/\n/g, ' ').trim())
    .filter(Boolean);

  return {
    type: 'doc',
    content:
      paragraphs.length > 0
        ? paragraphs.map((paragraph) => ({
            type: 'paragraph',
            content: [{ type: 'text', text: paragraph }],
          }))
        : [{ type: 'paragraph' }],
  };
}

export function draftBlocksToTipTapDoc(
  blocks: NonNullable<AIGenerateResponse['draft']['blocks']>,
): Record<string, unknown> {
  const content = blocks.flatMap((block): TipTapNode[] => {
    if (block.type === 'heading') {
      const requestedLevel = Number(block.level);
      const level = Number.isFinite(requestedLevel)
        ? Math.min(MAX_HEADING_LEVEL, Math.max(1, Math.trunc(requestedLevel)))
        : 2;
      return [
        {
          type: 'heading',
          attrs: { level },
          content: block.text ? [{ type: 'text', text: block.text }] : [],
        },
      ];
    }
    if (block.type === 'bullet_list') {
      const items = block.items || [];
      if (items.length === 0) return [];
      return [
        {
          type: 'bulletList',
          content: items.map((item) => ({
            type: 'listItem',
            content: [
              {
                type: 'paragraph',
                content: [{ type: 'text', text: item }],
              },
            ],
          })),
        },
      ];
    }
    return [
      {
        type: 'paragraph',
        content: block.text ? [{ type: 'text', text: block.text }] : [],
      },
    ];
  });

  return {
    type: 'doc',
    content: content.length > 0 ? content : [{ type: 'paragraph' }],
  };
}
