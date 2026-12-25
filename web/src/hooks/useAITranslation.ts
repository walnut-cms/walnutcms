import { useCallback, useRef, useState } from 'react';
import { translateEntryWithAI } from '@/hooks/useLocalization';
import type { AITranslateFailure } from '@/lib/api';

/** The top-level field a failure path such as `sections[2].text` is in. */
export function failureFieldKey(path: string): string {
  return path.split(/[.[]/)[0];
}

export type AITranslationState = {
  status: 'idle' | 'translating' | 'done' | 'error';
  /** Translated values of top-level fields, merged across retries. */
  fields: Record<string, unknown>;
  failed: AITranslateFailure[];
  error?: unknown;
};

const IDLE: AITranslationState = { status: 'idle', fields: {}, failed: [] };

/**
 * Translates an entry document with the AI plugin and keeps the result for
 * review. A retry translates the fields that failed again and merges them in.
 */
export function useAITranslation({
  siteId,
  typeKey,
  sourceLocale,
  targetLocale,
}: {
  siteId: string;
  typeKey: string;
  sourceLocale: string;
  targetLocale: string;
}) {
  const [state, setState] = useState<AITranslationState>(IDLE);
  // A newer request wins; an older one that settles late is ignored.
  const requestId = useRef(0);

  const translate = useCallback(
    async (document: Record<string, unknown>, fieldKeys?: string[]) => {
      const id = ++requestId.current;
      setState((current) => ({
        ...(fieldKeys ? current : IDLE),
        status: 'translating',
        error: undefined,
      }));
      try {
        const result = await translateEntryWithAI(siteId, {
          type_key: typeKey,
          source_locale: sourceLocale,
          target_locale: targetLocale,
          document,
          field_keys: fieldKeys,
        });
        if (id !== requestId.current) return null;
        setState((current) => {
          const retried = new Set(fieldKeys ?? []);
          // A retry replaces only the failures of the fields it covered.
          const keptFailures = fieldKeys
            ? current.failed.filter(
                (failure) => !retried.has(failureFieldKey(failure.path)),
              )
            : [];
          return {
            status: 'done',
            fields: fieldKeys
              ? { ...current.fields, ...result.fields }
              : result.fields,
            failed: [...keptFailures, ...result.failed_fields],
          };
        });
        return result;
      } catch (error) {
        if (id !== requestId.current) return null;
        setState((current) => ({
          ...(fieldKeys ? current : IDLE),
          status: 'error',
          error,
        }));
        return null;
      }
    },
    [siteId, typeKey, sourceLocale, targetLocale],
  );

  const reset = useCallback(() => {
    requestId.current += 1;
    setState(IDLE);
  }, []);

  return { ...state, translate, reset };
}
