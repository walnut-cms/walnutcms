import type * as React from 'react';

import { cn } from '@/lib/utils';

/**
 * A card with a header is a shell: the header sits on a muted fill and the
 * content is an inset well (see `CardContent`). Without a header there is no
 * shell to show, so the card is one flat frame.
 */
function Card({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card"
      className={cn(
        'group/card flex flex-col overflow-hidden rounded-xl border border-border bg-card text-card-foreground has-data-[slot=card-header]:bg-muted dark:has-data-[slot=card-header]:bg-card',
        className,
      )}
      {...props}
    />
  );
}

function CardHeader({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-header"
      className={cn(
        '@container/card-header grid auto-rows-min grid-rows-[auto_auto] items-start gap-x-4 gap-y-0.5 px-5 pb-3 pt-4 sm:px-6 has-data-[slot=card-action]:grid-cols-[minmax(0,1fr)_auto]',
        className,
      )}
      {...props}
    />
  );
}

function CardTitle({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-title"
      className={cn(
        'font-display text-[15px] font-medium leading-6 tracking-[-0.01em]',
        className,
      )}
      {...props}
    />
  );
}

function CardDescription({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-description"
      className={cn('text-muted-foreground text-[13px] leading-5', className)}
      {...props}
    />
  );
}

/**
 * A card title and its one-line description, exposed as a heading so a page of
 * cards keeps a navigable outline.
 */
function CardHeading({
  title,
  description,
  level = 2,
  className,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  level?: 2 | 3;
  className?: string;
}) {
  return (
    <div className={className}>
      <CardTitle role="heading" aria-level={level}>
        {title}
      </CardTitle>
      {description && (
        <CardDescription className="mt-0.5">{description}</CardDescription>
      )}
    </div>
  );
}

function CardAction({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-action"
      className={cn(
        'col-start-2 row-span-2 row-start-1 self-start justify-self-end',
        className,
      )}
      {...props}
    />
  );
}

function CardContent({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-content"
      className={cn(
        'min-h-0 flex-1 px-5 py-5 sm:px-6',
        // Under a header the content is the well. It overlaps the card's own
        // border by 1px on the sides and bottom, where the card clips it, so
        // the two outlines read as one line instead of a doubled one.
        'group-has-data-[slot=card-header]/card:-mx-px group-has-data-[slot=card-header]/card:rounded-xl group-has-data-[slot=card-header]/card:border group-has-data-[slot=card-header]/card:border-border group-has-data-[slot=card-header]/card:bg-card group-has-data-[slot=card-header]/card:last:-mb-px dark:group-has-data-[slot=card-header]/card:bg-surface-raised',
        className,
      )}
      {...props}
    />
  );
}

export {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardHeading,
  CardTitle,
};
