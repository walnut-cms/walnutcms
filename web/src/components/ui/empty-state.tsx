import type * as React from 'react';

import { cn } from '@/lib/utils';

function EmptyState({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="empty-state"
      className={cn(
        'flex flex-col items-center justify-center rounded-xl border border-dashed border-border-strong bg-muted px-6 py-12 text-center',
        className,
      )}
      {...props}
    />
  );
}

function EmptyStateIcon({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="empty-state-icon"
      className={cn(
        'mb-4 flex size-12 items-center justify-center rounded-[10px] border border-border bg-card text-foreground shadow-card [&_svg]:size-5',
        className,
      )}
      {...props}
    />
  );
}

function EmptyStateTitle({ className, ...props }: React.ComponentProps<'h3'>) {
  return (
    <h3
      data-slot="empty-state-title"
      className={cn('text-[15px] font-medium tracking-[-0.01em]', className)}
      {...props}
    />
  );
}

function EmptyStateDescription({
  className,
  ...props
}: React.ComponentProps<'p'>) {
  return (
    <p
      data-slot="empty-state-description"
      className={cn('mt-1 max-w-md text-sm text-muted-foreground', className)}
      {...props}
    />
  );
}

export { EmptyState, EmptyStateDescription, EmptyStateIcon, EmptyStateTitle };
