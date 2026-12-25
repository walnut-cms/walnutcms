import type * as React from 'react';
import { cn } from '@/lib/utils';

/**
 * A full-width note under the editor's action bar about the entry as a
 * whole, such as why it is read-only. One line of text with an icon, and
 * optionally actions on the right.
 */
export function EditorBanner({
  icon: Icon,
  tone = 'neutral',
  actions,
  children,
}: {
  icon: React.ComponentType<{ className?: string; 'aria-hidden'?: boolean }>;
  tone?: 'neutral' | 'warning';
  actions?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <div
      className={cn(
        'flex items-start gap-2.5 border-b border-border px-4 py-3 text-sm sm:px-5',
        tone === 'warning'
          ? 'bg-warning-solid/10 text-warning'
          : 'bg-muted/40 text-muted-foreground',
      )}
    >
      <Icon className="mt-0.5 h-4 w-4 shrink-0" aria-hidden={true} />
      <div className="min-w-0 flex-1">{children}</div>
      {actions && (
        <div className="-my-1 flex shrink-0 items-center gap-2">{actions}</div>
      )}
    </div>
  );
}
