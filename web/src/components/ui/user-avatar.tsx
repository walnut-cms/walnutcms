import { cva, type VariantProps } from 'class-variance-authority';
import type * as React from 'react';

import { cn } from '@/lib/utils';

const userAvatarVariants = cva(
  'flex shrink-0 items-center justify-center rounded-full border border-border bg-accent font-medium uppercase text-foreground',
  {
    variants: {
      size: {
        sm: 'size-6 text-xs',
        md: 'size-8 text-xs',
      },
    },
    defaultVariants: { size: 'md' },
  },
);

/** First character of a display name or email, or `?` when there is neither. */
function avatarInitial(name?: string | null): string {
  return (name?.trim() || '?').slice(0, 1).toUpperCase();
}

function UserAvatar({
  name,
  size,
  className,
  ...props
}: Omit<React.ComponentProps<'span'>, 'children'> &
  VariantProps<typeof userAvatarVariants> & { name?: string | null }) {
  return (
    <span
      data-slot="user-avatar"
      aria-hidden="true"
      className={cn(userAvatarVariants({ size }), className)}
      {...props}
    >
      {avatarInitial(name)}
    </span>
  );
}

export { UserAvatar };
