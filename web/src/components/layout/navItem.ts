import { cn } from '@/lib/utils';

/**
 * The navigation item look shared by the sidebar and in-page section navs.
 * Idle labels use the body colour so the list reads like the page; only
 * their icons are muted. The current item is a grey chip with a hairline and
 * the one lavender icon in the list, so the eye finds it first.
 */
export function navItemClassName(isActive: boolean) {
  return cn(
    'group relative flex h-[34px] items-center gap-2.5 rounded-[9px] px-2.5 text-sm font-medium tracking-[-0.01em] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40',
    isActive
      ? 'bg-selected text-foreground shadow-[inset_0_0_0_1px_hsl(var(--border-strong))] [&_svg]:text-brand'
      : 'text-foreground hover:bg-accent [&_svg]:text-muted-foreground hover:[&_svg]:text-foreground',
  );
}

export const navGroupLabelClassName =
  'px-2.5 text-[11px] font-medium uppercase tracking-[0.06em] text-muted-foreground';
