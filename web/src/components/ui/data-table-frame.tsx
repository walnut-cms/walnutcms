import type * as React from 'react';

import { cn } from '@/lib/utils';
import { Card } from './card';

/**
 * The card frame around a full-width table. A table on its own fills the frame
 * flat. When a footer follows it, the frame becomes a shell: the table is the
 * well and the footer sits on the muted fill, as in `Card`. The well overlaps
 * the frame's border by 1px so the two outlines read as one line.
 */
function DataTableFrame({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <Card
      data-slot="data-table-frame"
      className={cn(
        'has-[>[data-slot=table-container]:not(:last-child)]:bg-muted dark:has-[>[data-slot=table-container]:not(:last-child)]:bg-card',
        '[&>[data-slot=table-container]:not(:last-child)]:-mx-px [&>[data-slot=table-container]:not(:last-child)]:-mt-px [&>[data-slot=table-container]:not(:last-child)]:w-auto [&>[data-slot=table-container]:not(:last-child)]:rounded-xl [&>[data-slot=table-container]:not(:last-child)]:border [&>[data-slot=table-container]:not(:last-child)]:border-border [&>[data-slot=table-container]:not(:last-child)]:bg-card dark:[&>[data-slot=table-container]:not(:last-child)]:bg-surface-raised',
        className,
      )}
      {...props}
    />
  );
}

export { DataTableFrame };
