import type { FormAnswerFilters, FormField } from '@/lib/api';

const param = (key: string) => `filter[${key}]`;

/** Only fields with a fixed set of answers; search covers the others. */
export function canFilterByAnswer(field: FormField): boolean {
  return field.type === 'select' || field.type === 'checkbox';
}

/** The filters as query parameters, for the API. */
export function answerFilterParams(
  answers: FormAnswerFilters,
): Record<string, string[]> {
  return Object.fromEntries(
    Object.entries(answers).map(([key, values]) => [param(key), values]),
  );
}

/** Whether a page URL carries filters, before the form's fields are known. */
export function hasAnswerFilters(search: URLSearchParams): boolean {
  return [...search.keys()].some((key) => key.startsWith('filter['));
}

/** Reads the filters from a page URL, skipping any the form cannot apply. */
export function readAnswerFilters(
  search: URLSearchParams,
  fields: FormField[],
): FormAnswerFilters {
  const answers: FormAnswerFilters = {};
  for (const field of fields) {
    const values = search.getAll(param(field.key));
    if (values.length === 0 || !canFilterByAnswer(field)) continue;
    if (
      field.type === 'checkbox' &&
      (values.length > 1 || !['true', 'false'].includes(values[0]))
    )
      continue;
    answers[field.key] = values;
  }
  return answers;
}

/** The page URL with one field's filter replaced; no values removes it. */
export function withAnswerFilter(
  search: URLSearchParams,
  key: string,
  values: string[],
): URLSearchParams {
  const next = new URLSearchParams(search);
  next.delete(param(key));
  for (const value of values) next.append(param(key), value);
  return next;
}
