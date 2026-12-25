import type * as React from 'react';

import { cn } from '@/lib/utils';
import { Label } from './label';

export function fieldHintId(id: string) {
  return `${id}-hint`;
}

export function fieldErrorId(id: string) {
  return `${id}-error`;
}

/** The `aria-describedby` value for the control inside a `Field`. */
export function fieldDescribedBy(id: string, hint?: boolean, error?: string) {
  return (
    [hint ? fieldHintId(id) : null, error ? fieldErrorId(id) : null]
      .filter(Boolean)
      .join(' ') || undefined
  );
}

/**
 * A stacked form control: its label, the control, then a hint and an error.
 * Give the control `id={id}`, `aria-invalid` when `error` is set, and
 * `aria-describedby={fieldDescribedBy(id, Boolean(hint), error)}`.
 */
function Field({
  id,
  label,
  hint,
  error,
  className,
  children,
}: {
  id: string;
  label: React.ReactNode;
  hint?: React.ReactNode;
  error?: string;
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <div data-slot="field" className={cn('grid min-w-0 gap-2', className)}>
      <Label htmlFor={id}>{label}</Label>
      {children}
      {hint && (
        <p id={fieldHintId(id)} className="text-xs text-muted-foreground">
          {hint}
        </p>
      )}
      {error && (
        <p id={fieldErrorId(id)} className="text-xs text-destructive">
          {error}
        </p>
      )}
    </div>
  );
}

export { Field };
