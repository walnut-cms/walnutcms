import { X } from '@phosphor-icons/react';
import type { ReactNode } from 'react';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

/** A picked value with a button that takes it away. */
export function RemovableChip({
  icon,
  children,
  removeLabel,
  onRemove,
  title,
  className,
}: {
  icon?: ReactNode;
  children: ReactNode;
  removeLabel: string;
  onRemove: () => void;
  title?: string;
  className?: string;
}) {
  return (
    <span
      title={title}
      className={cn(
        'inline-flex h-7 max-w-full items-center gap-1.5 rounded-md bg-foreground/5 pr-0.5 pl-2 text-[13px]',
        className,
      )}
    >
      {icon}
      <span className="min-w-0 truncate">{children}</span>
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        className="size-6 text-muted-foreground hover:text-foreground max-sm:size-6"
        aria-label={removeLabel}
        onClick={onRemove}
      >
        <X className="size-3" />
      </Button>
    </span>
  );
}
