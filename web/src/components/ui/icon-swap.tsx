import { type ReactNode, useRef } from 'react';

/**
 * Holds an icon that swaps for another, such as a copy icon turning into a
 * tick. When `id` changes the new icon blurs and scales into place (the
 * `icon-swap` utility). The first render does not animate, so a page of
 * buttons does not flicker on load.
 */
export function IconSwap({
  id,
  children,
}: {
  id: string;
  children: ReactNode;
}) {
  const firstId = useRef(id);
  const hasSwapped = useRef(false);
  if (id !== firstId.current) hasSwapped.current = true;

  return (
    <span key={id} className={hasSwapped.current ? 'icon-swap' : 'inline-flex'}>
      {children}
    </span>
  );
}
