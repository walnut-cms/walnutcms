import type * as React from 'react';

import { cn } from '@/lib/utils';

function Section({ className, ...props }: React.ComponentProps<'section'>) {
  return (
    <section
      data-slot="section"
      className={cn(
        'flex flex-col gap-5 py-7 first:pt-1 last:pb-1 [&+[data-slot=section]]:border-t [&+[data-slot=section]]:border-border/60',
        className,
      )}
      {...props}
    />
  );
}

function SectionHeader({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="section-header"
      className={cn(
        'grid auto-rows-min grid-rows-[auto_auto] items-start gap-1 has-data-[slot=section-action]:grid-cols-[1fr_auto]',
        className,
      )}
      {...props}
    />
  );
}

function SectionTitle({ className, ...props }: React.ComponentProps<'h3'>) {
  return (
    <h3
      data-slot="section-title"
      className={cn(
        'font-display text-[15px] font-medium leading-6 tracking-[-0.01em]',
        className,
      )}
      {...props}
    />
  );
}

function SectionDescription({
  className,
  ...props
}: React.ComponentProps<'p'>) {
  return (
    <p
      data-slot="section-description"
      className={cn('text-muted-foreground text-sm', className)}
      {...props}
    />
  );
}

function SectionAction({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="section-action"
      className={cn(
        'col-start-2 row-span-2 row-start-1 self-start justify-self-end',
        className,
      )}
      {...props}
    />
  );
}

function SectionContent({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="section-content"
      className={cn('flex flex-col gap-4', className)}
      {...props}
    />
  );
}

export {
  Section,
  SectionAction,
  SectionContent,
  SectionDescription,
  SectionHeader,
  SectionTitle,
};
