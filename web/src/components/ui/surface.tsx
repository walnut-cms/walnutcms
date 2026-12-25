import { cva, type VariantProps } from 'class-variance-authority';
import type * as React from 'react';

import { cn } from '@/lib/utils';

const surfaceVariants = cva('rounded-xl border text-card-foreground', {
  variants: {
    variant: {
      default: 'border-border bg-card shadow-card',
      muted: 'border-border bg-muted',
      interactive:
        'border-border bg-card shadow-card transition-[border-color,background-color,box-shadow] hover:border-border-strong hover:bg-muted',
    },
    padding: {
      none: '',
      compact: 'p-4',
      default: 'p-5 sm:p-6',
    },
  },
  defaultVariants: {
    variant: 'default',
    padding: 'default',
  },
});

function Surface({
  className,
  variant,
  padding,
  ...props
}: React.ComponentProps<'div'> & VariantProps<typeof surfaceVariants>) {
  return (
    <div
      data-slot="surface"
      className={cn(surfaceVariants({ variant, padding }), className)}
      {...props}
    />
  );
}

export { Surface };
