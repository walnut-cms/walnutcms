import { Sparkle } from '@phosphor-icons/react';
import { Button } from '@/components/ui/button';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { cn } from '@/lib/utils';

export function AIAssistButton({
  label,
  onClick,
  size = 'icon-sm',
  className,
}: {
  label: string;
  onClick: () => void;
  size?: 'icon' | 'icon-sm';
  className?: string;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size={size}
          className={cn('shrink-0 text-muted-foreground', className)}
          onClick={onClick}
          aria-label={label}
        >
          <Sparkle />
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}
