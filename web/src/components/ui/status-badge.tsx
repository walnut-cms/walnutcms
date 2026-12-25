import { cva, type VariantProps } from 'class-variance-authority';
import type * as React from 'react';

import { cn } from '@/lib/utils';

const statusBadgeVariants = cva(
  'inline-flex h-6 w-fit shrink-0 items-center gap-1.5 rounded-full border px-2.5 text-xs font-medium leading-4',
  {
    variants: {
      tone: {
        neutral: 'border-border bg-accent text-foreground/80',
        info: 'border-info-solid/20 bg-info-solid/12 text-info',
        success: 'border-success-solid/20 bg-success-solid/10 text-success',
        warning: 'border-warning-solid/25 bg-warning-solid/10 text-warning',
        danger:
          'border-destructive-solid/20 bg-destructive-solid/10 text-destructive',
      },
    },
    defaultVariants: { tone: 'neutral' },
  },
);

function StatusBadge({
  className,
  tone,
  ...props
}: React.ComponentProps<'span'> & VariantProps<typeof statusBadgeVariants>) {
  return (
    <span
      data-slot="status-badge"
      className={cn(statusBadgeVariants({ tone }), className)}
      {...props}
    />
  );
}

export { StatusBadge };
