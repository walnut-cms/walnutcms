import { cva, type VariantProps } from 'class-variance-authority';
import type * as React from 'react';

import { cn } from '@/lib/utils';

const noticeVariants = cva(
  'flex items-start gap-2.5 rounded-xl border p-3 text-sm [&>svg]:mt-0.5 [&>svg]:size-4 [&>svg]:shrink-0',
  {
    variants: {
      tone: {
        neutral: 'border-border bg-muted text-foreground',
        info: 'border-info-solid/25 bg-info-solid/10 text-info',
        success: 'border-success-solid/25 bg-success-solid/10 text-success',
        warning: 'border-warning-solid/30 bg-warning-solid/10 text-warning',
        danger:
          'border-destructive-solid/25 bg-destructive-solid/10 text-destructive',
      },
    },
    defaultVariants: { tone: 'neutral' },
  },
);

function Notice({
  className,
  tone,
  ...props
}: React.ComponentProps<'div'> & VariantProps<typeof noticeVariants>) {
  return (
    <div
      data-slot="notice"
      className={cn(noticeVariants({ tone }), className)}
      {...props}
    />
  );
}

export { Notice };
