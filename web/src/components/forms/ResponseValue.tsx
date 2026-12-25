import { Check, X } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { i18n } from '@/i18n';
import type { FormField } from '@/lib/api';

/** Turns a stored answer into text, using option labels for select fields. */
export function responseValueText(
  field: FormField | undefined,
  value: unknown,
): string {
  if (value === undefined || value === null || value === '') return '';
  if (field?.type === 'select') {
    const option = field.options?.find((item) => item.value === value);
    if (option) return option.label;
  }
  if (typeof value === 'boolean')
    return value ? i18n.t('common:yes') : i18n.t('common:no');
  if (typeof value === 'object') return JSON.stringify(value);
  return String(value);
}

/**
 * One answer of a form response. `cell` keeps it on one truncated line for the
 * responses table; `full` wraps the whole answer for the response dialog.
 */
export function ResponseValue({
  field,
  value,
  variant,
}: {
  field?: FormField;
  value: unknown;
  variant: 'cell' | 'full';
}) {
  const { t } = useTranslation('forms');
  if (field?.type === 'checkbox' && variant === 'cell') {
    return value === true ? (
      <Check
        className="h-4 w-4 text-foreground"
        aria-label={t('responses.checked')}
      />
    ) : (
      <X
        className="h-4 w-4 text-muted-foreground"
        aria-label={t('responses.notChecked')}
      />
    );
  }

  const text = responseValueText(field, value);
  if (!text) {
    return <span className="text-muted-foreground">—</span>;
  }

  if (variant === 'cell') {
    return <span className="block max-w-64 truncate">{text}</span>;
  }

  if (field?.type === 'email') {
    return (
      <a
        href={`mailto:${text}`}
        className="break-all underline decoration-border-strong underline-offset-4 hover:decoration-foreground"
      >
        {text}
      </a>
    );
  }

  return <span className="whitespace-pre-wrap break-words">{text}</span>;
}
