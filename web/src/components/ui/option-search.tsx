import { CaretDown, Check } from '@phosphor-icons/react';
import { type ReactNode, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import { selectTriggerClassName } from '@/components/ui/select';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { cn } from '@/lib/utils';

/** Matches listed at once. Longer lists are narrowed by searching. */
export const OPTION_LIMIT = 50;

/** What is typed into a picker, and the settled text to ask the server for. */
export function useOptionSearch() {
  const [search, setSearch] = useState('');
  const query = useDebouncedValue(search, 200).trim();
  return { search, setSearch, query };
}

type Option = { id: string; name: string };

/**
 * The searchable list inside a picker. The server does the searching, so a
 * list with thousands of options only ever renders a screenful.
 */
export function OptionSearch<T extends Option>({
  search: { search, setSearch, query },
  result: { options, hasMore, isSuccess, isError, isPlaceholderData },
  searchPlaceholder,
  selectedIds,
  clearLabel,
  onSelect,
}: {
  search: ReturnType<typeof useOptionSearch>;
  result: {
    options: T[];
    hasMore?: boolean;
    isSuccess: boolean;
    isError: boolean;
    isPlaceholderData: boolean;
  };
  searchPlaceholder: string;
  selectedIds: string[];
  /** A row above the options that clears the selection. */
  clearLabel?: string;
  onSelect: (option: T | null) => void;
}) {
  const { t } = useTranslation(['common', 'errors']);
  const clearable = Boolean(clearLabel) && !search;

  // Results arrive after the keystroke that asked for them, and cmdk does not
  // highlight a new first row by itself.
  const [highlighted, setHighlighted] = useState('');
  const values = [
    ...(clearable ? ['none'] : []),
    ...options.map(({ id }) => id),
  ];
  const value = values.includes(highlighted) ? highlighted : (values[0] ?? '');
  const settled = search.trim() === query && !isPlaceholderData;

  return (
    <Command
      shouldFilter={false}
      label={searchPlaceholder}
      value={value}
      onValueChange={setHighlighted}
      onKeyDown={(event) => {
        // The rows still belong to the previous search, so Enter would pick
        // an option that does not match what is typed.
        if (event.key === 'Enter' && !settled) event.preventDefault();
      }}
    >
      <CommandInput
        placeholder={searchPlaceholder}
        value={search}
        onValueChange={(next) => {
          setSearch(next);
          setHighlighted('');
        }}
      />
      <CommandList>
        {isSuccess && <CommandEmpty>{t('noResults')}</CommandEmpty>}
        {isError && (
          <p role="alert" className="px-3 py-4 text-sm text-destructive">
            {t('errors:unexpected')}
          </p>
        )}
        <CommandGroup>
          {clearable && clearLabel && (
            <OptionRow
              value="none"
              label={clearLabel}
              selected={selectedIds.length === 0}
              onSelect={() => onSelect(null)}
            />
          )}
          {options.map((option) => (
            <OptionRow
              key={option.id}
              value={option.id}
              label={option.name}
              selected={selectedIds.includes(option.id)}
              onSelect={() => onSelect(option)}
            />
          ))}
        </CommandGroup>
        {hasMore && (
          <p className="px-3 pt-1 pb-3 text-xs text-muted-foreground">
            {t('picker.more', { count: OPTION_LIMIT })}
          </p>
        )}
      </CommandList>
    </Command>
  );
}

function OptionRow({
  value,
  label,
  selected,
  onSelect,
}: {
  value: string;
  label: string;
  selected: boolean;
  onSelect: () => void;
}) {
  return (
    <CommandItem value={value} onSelect={onSelect}>
      <Check className={cn('mr-2 size-4', !selected && 'opacity-0')} />
      <span className="min-w-0 wrap-anywhere">{label}</span>
    </CommandItem>
  );
}

export function OptionPopover({
  id,
  label,
  value,
  disabled,
  describedBy,
  children,
}: {
  id?: string;
  label: string;
  value: string;
  disabled?: boolean;
  describedBy?: string;
  children: (close: () => void) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    // Modal, so the list still scrolls with the wheel inside a dialog.
    <Popover modal open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          id={id}
          type="button"
          role="combobox"
          aria-label={label}
          aria-expanded={open}
          aria-describedby={describedBy}
          data-size="default"
          disabled={disabled}
          className={cn(selectTriggerClassName, 'w-full')}
        >
          <span className="truncate">{value}</span>
          <CaretDown className="size-4 opacity-50" />
        </button>
      </PopoverTrigger>
      <PopoverContent
        className="w-(--radix-popover-trigger-width) min-w-56 overflow-hidden p-0"
        align="start"
      >
        {children(() => setOpen(false))}
      </PopoverContent>
    </Popover>
  );
}
