import { MagnifyingGlass } from '@phosphor-icons/react';
import { createContext, useContext, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import {
  Command,
  CommandEmpty,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command';
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog';
import { contentListHref } from '@/lib/contentList';
import { formatShortcut, isModKey } from '@/lib/shortcuts';
import type { CollectionNavigationItem, NavigationItem } from './navigation';

/** Opens quick search; the layout provides it to the pages in the panel. */
export const QuickSearchContext = createContext<() => void>(() => undefined);

/** The search field look-alike at the top of the panel. */
export function QuickSearchButton() {
  const { t } = useTranslation();
  const open = useContext(QuickSearchContext);
  return (
    <button
      type="button"
      onClick={open}
      aria-label={t('nav.jump')}
      className="flex h-9 w-64 items-center gap-2 rounded-lg border border-border bg-card px-3 text-sm text-muted-foreground transition-colors hover:border-border-strong hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/30 dark:bg-surface-raised"
    >
      <MagnifyingGlass className="size-4 shrink-0" />
      <span className="flex-1 text-left font-medium">{t('nav.search')}</span>
      <kbd className="rounded-md border border-border bg-muted px-1.5 font-sans text-xs text-muted-foreground">
        {formatShortcut('Mod+K')}
      </kbd>
    </button>
  );
}

/** Mod+K opens it, unless focus is in a field, the editor, or a dialog. */
function isQuickSearchShortcut(event: KeyboardEvent) {
  if (
    !isModKey(event) ||
    event.key.toLowerCase() !== 'k' ||
    event.altKey ||
    event.shiftKey ||
    event.defaultPrevented ||
    event.isComposing
  )
    return false;
  return !(
    event.target instanceof HTMLElement &&
    event.target.closest(
      'input,textarea,[contenteditable=true],[role=dialog],[role=alertdialog]',
    )
  );
}

/**
 * Jumps to any page in the sidebar, or searches a content type's entries.
 * The list is filtered here rather than by cmdk, because the "search in"
 * rows depend on the typed term.
 */
export function QuickSearch({
  pages,
  collections,
  open,
  onOpenChange,
}: {
  pages: NavigationItem[];
  collections: CollectionNavigationItem[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [term, setTerm] = useState('');

  useEffect(() => {
    function keydown(event: KeyboardEvent) {
      if (!isQuickSearchShortcut(event)) return;
      event.preventDefault();
      onOpenChange(true);
    }
    window.addEventListener('keydown', keydown);
    return () => window.removeEventListener('keydown', keydown);
  }, [onOpenChange]);

  const changeOpen = (value: boolean) => {
    if (!value) setTerm('');
    onOpenChange(value);
  };
  const go = (href: string) => {
    changeOpen(false);
    navigate(href);
  };

  const query = term.trim();
  const results: NavigationItem[] = pages.filter((item) =>
    item.name.toLowerCase().includes(query.toLowerCase()),
  );
  if (query) {
    for (const item of collections)
      results.push({
        name: t('nav.searchIn', { type: item.name, term: query }),
        href: contentListHref(item.typeKey, { q: query }),
        icon: MagnifyingGlass,
      });
  }

  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogContent className="gap-3 p-4 sm:p-4" aria-describedby={undefined}>
        <DialogTitle>{t('nav.jump')}</DialogTitle>
        <Command
          label={t('nav.jump')}
          shouldFilter={false}
          loop
          className="bg-transparent"
        >
          <CommandInput
            placeholder={t('nav.searchPlaceholder')}
            value={term}
            onValueChange={setTerm}
          />
          <CommandList className="mt-2 max-h-[min(50dvh,24rem)]">
            <CommandEmpty>{t('nav.noResults')}</CommandEmpty>
            {results.map((item) => (
              <CommandItem
                key={item.href}
                value={item.href}
                onSelect={() => go(item.href)}
                className="gap-3 rounded-lg px-3 py-2"
              >
                <item.icon className="size-4 shrink-0 text-muted-foreground" />
                <span className="truncate">{item.name}</span>
              </CommandItem>
            ))}
          </CommandList>
        </Command>
      </DialogContent>
    </Dialog>
  );
}
