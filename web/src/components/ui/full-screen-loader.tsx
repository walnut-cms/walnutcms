import { CircleNotch as LoaderCircle } from '@phosphor-icons/react';

export function FullScreenLoader({ label }: { label?: string }) {
  return (
    <div
      role="status"
      className="flex min-h-screen items-center justify-center bg-sidebar"
    >
      <div className="flex flex-col items-center gap-3">
        <LoaderCircle className="h-8 w-8 animate-spin text-primary" />
        {label && (
          <span className="text-sm text-muted-foreground">{label}</span>
        )}
      </div>
    </div>
  );
}
