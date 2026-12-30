import { cn } from '@/lib/utils';

/** Marks a navigation item that needs attention. */
export function NavDot({
  tone,
  label,
  className,
}: {
  tone: 'warning' | 'danger';
  /** Read after the item's name by screen readers. */
  label: string;
  className?: string;
}) {
  return (
    <>
      <span
        aria-hidden="true"
        className={cn(
          'ml-auto size-1.5 shrink-0 rounded-full',
          tone === 'danger' ? 'bg-destructive-solid' : 'bg-warning-solid',
          className,
        )}
      />
      <span className="sr-only">{label}</span>
    </>
  );
}
