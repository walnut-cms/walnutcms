import { ArrowLeft } from '@phosphor-icons/react';
import type * as React from 'react';
import { Link } from 'react-router';

import { cn } from '@/lib/utils';

function Page({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="page"
      className={cn('page-enter space-y-6 pb-10 lg:space-y-7', className)}
      {...props}
    />
  );
}

function PageHeader({ className, ...props }: React.ComponentProps<'header'>) {
  return (
    <header
      data-slot="page-header"
      className={cn(
        'flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between',
        className,
      )}
      {...props}
    />
  );
}

function PageHeading({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="page-heading"
      className={cn('min-w-0 space-y-1', className)}
      {...props}
    />
  );
}

function PageTitle({ className, ...props }: React.ComponentProps<'h1'>) {
  return (
    <h1
      data-slot="page-title"
      className={cn(
        'font-display text-xl font-medium tracking-[-0.02em] text-foreground sm:text-3xl',
        className,
      )}
      {...props}
    />
  );
}

function PageDescription({ className, ...props }: React.ComponentProps<'p'>) {
  return (
    <p
      data-slot="page-description"
      className={cn(
        'max-w-2xl text-[15px] tracking-[-0.01em] text-muted-foreground',
        className,
      )}
      {...props}
    />
  );
}

function BackLink({
  to,
  className,
  children,
  ...props
}: React.ComponentProps<typeof Link>) {
  return (
    <Link
      data-slot="back-link"
      to={to}
      className={cn(
        'inline-flex w-fit items-center gap-2 rounded-md text-sm font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/35',
        className,
      )}
      {...props}
    >
      <ArrowLeft className="size-4 shrink-0" />
      {children}
    </Link>
  );
}

function PageActions({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="page-actions"
      className={cn('flex shrink-0 flex-wrap items-center gap-2', className)}
      {...props}
    />
  );
}

export {
  BackLink,
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
};
