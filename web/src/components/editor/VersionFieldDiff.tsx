import { useMemo } from 'react';
import { i18n } from '@/i18n';
import { type TaxonomyTerm } from '@/lib/api';
import { fieldValueToText } from './document';

interface DiffSegment {
  kind: 'same' | 'added' | 'removed';
  text: string;
}

// Word-level diffs get quadratic in input size; past this many tokens we
// fall back to stacked before/after blocks instead of an inline diff.
const MAX_DIFF_TOKENS = 1500;

function diffWords(base: string, target: string): DiffSegment[] | null {
  const baseTokens = base.split(/(\s+)/).filter(Boolean);
  const targetTokens = target.split(/(\s+)/).filter(Boolean);
  if (
    baseTokens.length > MAX_DIFF_TOKENS ||
    targetTokens.length > MAX_DIFF_TOKENS
  ) {
    return null;
  }

  const n = baseTokens.length;
  const m = targetTokens.length;
  const lcs: Uint16Array[] = Array.from(
    { length: n + 1 },
    () => new Uint16Array(m + 1),
  );
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i][j] =
        baseTokens[i] === targetTokens[j]
          ? lcs[i + 1][j + 1] + 1
          : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
    }
  }

  const segments: DiffSegment[] = [];
  const push = (kind: DiffSegment['kind'], text: string) => {
    const last = segments[segments.length - 1];
    if (last && last.kind === kind) {
      last.text += text;
    } else {
      segments.push({ kind, text });
    }
  };

  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (baseTokens[i] === targetTokens[j]) {
      push('same', baseTokens[i]);
      i++;
      j++;
    } else if (lcs[i + 1][j] >= lcs[i][j + 1]) {
      push('removed', baseTokens[i]);
      i++;
    } else {
      push('added', targetTokens[j]);
      j++;
    }
  }
  while (i < n) {
    push('removed', baseTokens[i]);
    i++;
  }
  while (j < m) {
    push('added', targetTokens[j]);
    j++;
  }
  return segments;
}

export function VersionFieldDiff({
  label,
  baseValue,
  targetValue,
}: {
  label: string;
  baseValue: unknown;
  targetValue: unknown;
}) {
  const baseText = fieldValueToText(baseValue);
  const targetText = fieldValueToText(targetValue);
  const segments = useMemo(
    () => diffWords(baseText, targetText),
    [baseText, targetText],
  );

  return (
    <div className="space-y-1.5">
      <div className="text-xs font-medium text-muted-foreground">{label}</div>
      {segments ? (
        <div className="whitespace-pre-wrap text-sm leading-relaxed">
          {segments.map((segment, index) =>
            segment.kind === 'same' ? (
              <span key={index}>{segment.text}</span>
            ) : segment.kind === 'removed' ? (
              <del
                key={index}
                className="rounded-sm bg-destructive-solid/15 px-0.5 text-destructive"
              >
                {segment.text}
              </del>
            ) : (
              <ins
                key={index}
                className="rounded-sm bg-success-solid/15 px-0.5 text-success no-underline"
              >
                {segment.text}
              </ins>
            ),
          )}
        </div>
      ) : (
        <div className="space-y-3">
          <div className="whitespace-pre-wrap border-l-2 border-destructive-solid/60 pl-3 text-sm leading-relaxed">
            {baseText || (
              <span className="text-muted-foreground">
                {i18n.t('content:versions.emptyField')}
              </span>
            )}
          </div>
          <div className="whitespace-pre-wrap border-l-2 border-success-solid/60 pl-3 text-sm leading-relaxed">
            {targetText || (
              <span className="text-muted-foreground">
                {i18n.t('content:versions.emptyField')}
              </span>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

export function taxonomyTermNames(terms: TaxonomyTerm[] | undefined): string {
  if (!terms || terms.length === 0) {
    return i18n.t('content:versions.none');
  }
  return terms.map((term) => term.name).join(', ');
}
