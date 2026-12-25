import { Slot } from '@radix-ui/react-slot';
import { cva, type VariantProps } from 'class-variance-authority';
import type * as React from 'react';

import { cn } from '@/lib/utils';

const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-lg text-sm font-medium tracking-[-0.01em] [transition:background-color_150ms,border-color_150ms,color_150ms,box-shadow_150ms,filter_150ms,scale_160ms_var(--ease-out)] disabled:pointer-events-none disabled:opacity-45 motion-safe:active:scale-[0.97] [&_svg]:pointer-events-none [&_svg:not([class*='size-'])]:size-4 [&_svg]:shrink-0 outline-none focus-visible:ring-ring/30 focus-visible:ring-[3px] aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive",
  {
    variants: {
      variant: {
        default:
          'border border-transparent bg-brand text-brand-foreground shadow-button hover:brightness-95',
        neutral:
          'border border-transparent bg-primary text-primary-foreground shadow-button hover:brightness-110 dark:hover:brightness-95',
        destructive:
          'border border-transparent bg-destructive-solid text-destructive-foreground shadow-button hover:brightness-105 focus-visible:ring-destructive/40',
        outline:
          'border border-border-strong bg-card text-foreground hover:bg-accent dark:bg-surface-raised dark:hover:bg-accent',
        secondary:
          'border border-transparent bg-accent text-foreground hover:bg-selected',
        ghost:
          'border border-transparent text-foreground hover:bg-accent hover:text-accent-foreground',
        link: 'border border-transparent text-violet underline-offset-4 hover:underline',
      },
      size: {
        default:
          'h-9 px-4 has-[>svg:first-child]:ps-3.5 has-[>svg:last-child:not(:first-child)]:pe-3.5 max-sm:h-10',
        sm: 'h-8 gap-1.5 px-3 text-[13px] has-[>svg:first-child]:ps-2.5 has-[>svg:last-child:not(:first-child)]:pe-2.5 max-sm:h-9',
        xs: 'h-7 gap-1 rounded-md px-2.5 text-xs max-sm:h-8',
        icon: 'size-9 max-sm:size-10',
        'icon-sm': 'size-8 max-sm:size-9',
        'icon-xs': 'size-7 rounded-md max-sm:size-8',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
);

function Button({
  className,
  variant = 'default',
  size = 'default',
  asChild = false,
  ...props
}: React.ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean;
  }) {
  const Comp = asChild ? Slot : 'button';

  return (
    <Comp
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  );
}

export { Button, buttonVariants };
