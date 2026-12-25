import { cn } from '@/lib/utils';
import { CopyButton } from './copy-button';

function CopyField({
  value,
  label,
  className,
}: {
  value: string;
  /** Accessible name of the copy button, e.g. "Copy REST base URL". */
  label: string;
  className?: string;
}) {
  return (
    <div
      data-slot="copy-field"
      className={cn(
        'flex min-w-0 items-center gap-2 rounded-lg border border-border bg-muted/50 py-1.5 pr-1.5 pl-3',
        className,
      )}
    >
      <code
        className="min-w-0 flex-1 overflow-x-auto whitespace-nowrap font-mono text-xs"
        title={value}
      >
        {value}
      </code>
      <CopyButton value={value} label={label} size="icon-sm" />
    </div>
  );
}

export { CopyField };
