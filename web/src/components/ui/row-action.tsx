import { DotsThree } from '@phosphor-icons/react';
import type * as React from 'react';

import { cn } from '@/lib/utils';
import { Button } from './button';
import { Tooltip, TooltipContent, TooltipTrigger } from './tooltip';

/**
 * Row actions follow one rule: up to two actions are neutral icon buttons with
 * a tooltip, more than two go in a `…` menu. Colour only appears on hover, and
 * only for a destructive action.
 */
function RowAction({
  label,
  destructive,
  className,
  children,
  ...props
}: Omit<
  React.ComponentProps<typeof Button>,
  'variant' | 'size' | 'aria-label'
> & {
  label: string;
  destructive?: boolean;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={label}
          className={cn(
            'text-muted-foreground',
            destructive &&
              'hover:bg-destructive-solid/10 hover:text-destructive dark:hover:bg-destructive-solid/15',
            className,
          )}
          {...props}
        >
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

function RowActions({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="row-actions"
      className={cn('flex items-center justify-end gap-1', className)}
      {...props}
    />
  );
}

/** Trigger for a row's `…` menu. Render inside DropdownMenuTrigger asChild. */
function RowMenuButton({
  label,
  className,
  ...props
}: Omit<
  React.ComponentProps<typeof Button>,
  'variant' | 'size' | 'aria-label'
> & {
  label: string;
}) {
  return (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-label={label}
      className={cn('text-muted-foreground', className)}
      {...props}
    >
      <DotsThree />
    </Button>
  );
}

export { RowAction, RowActions, RowMenuButton };
