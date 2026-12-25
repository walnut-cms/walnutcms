import { Plus, X } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  OPTION_LIMIT,
  OptionPopover,
  OptionSearch,
  useOptionSearch,
} from '@/components/ui/option-search';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import { useTaxonomyTerms, useTermsById } from '@/hooks/useTaxonomies';
import type { TaxonomyTerm } from '@/lib/api';
import { cn } from '@/lib/utils';

type TermOptionsProps = {
  siteId: string;
  taxonomyKey: string;
  searchPlaceholder: string;
  selectedTermIds: string[];
  /** A row above the terms that clears the selection. */
  clearLabel?: string;
  /** A term that cannot be picked, such as the one being edited. */
  excludedTermId?: string;
  onSelect: (term: TaxonomyTerm | null) => void;
};

function TermOptions({
  siteId,
  taxonomyKey,
  searchPlaceholder,
  selectedTermIds,
  clearLabel,
  excludedTermId,
  onSelect,
}: TermOptionsProps) {
  const search = useOptionSearch();
  const { data, isSuccess, isError, isPlaceholderData } = useTaxonomyTerms(
    siteId,
    taxonomyKey,
    { search: search.query, limit: OPTION_LIMIT },
  );
  return (
    <OptionSearch
      search={search}
      result={{
        options: data?.items.filter((term) => term.id !== excludedTermId) ?? [],
        hasMore: data?.hasMore,
        isSuccess,
        isError,
        isPlaceholderData,
      }}
      searchPlaceholder={searchPlaceholder}
      selectedIds={selectedTermIds}
      clearLabel={clearLabel}
      onSelect={onSelect}
    />
  );
}

type TermPickerProps = Pick<
  TermOptionsProps,
  'siteId' | 'taxonomyKey' | 'searchPlaceholder' | 'selectedTermIds'
> & {
  /** Terms whose names are already loaded, such as the entry's saved ones. */
  knownTerms?: TaxonomyTerm[];
  onChange: (termIds: string[]) => void;
};

/**
 * The selected terms with their names. Names come from the terms already on
 * the page and the ones picked here; any other ID is looked up.
 */
function useSelectedTerms({
  siteId,
  taxonomyKey,
  selectedTermIds,
  knownTerms = [],
}: Pick<
  TermPickerProps,
  'siteId' | 'taxonomyKey' | 'selectedTermIds' | 'knownTerms'
>) {
  const [pickedTerms, setPickedTerms] = useState<TaxonomyTerm[]>([]);
  const termsById = new Map(
    [...knownTerms, ...pickedTerms].map((term) => [term.id, term]),
  );
  const { data } = useTermsById(
    siteId,
    taxonomyKey,
    selectedTermIds.filter((id) => !termsById.has(id)),
  );
  for (const term of data?.items ?? []) termsById.set(term.id, term);

  return {
    selectedTerms: selectedTermIds.flatMap((id) => termsById.get(id) ?? []),
    rememberTerm: (term: TaxonomyTerm) =>
      setPickedTerms((previous) => [...previous, term]),
  };
}

export function TermSelect({
  id,
  label,
  placeholder,
  clearLabel,
  excludedTermId,
  onChange,
  knownTerms,
  ...source
}: TermPickerProps & {
  id?: string;
  label: string;
  placeholder: string;
  clearLabel: string;
  excludedTermId?: string;
}) {
  const { selectedTerms, rememberTerm } = useSelectedTerms({
    ...source,
    knownTerms,
  });
  const empty = source.selectedTermIds.length === 0;

  return (
    <OptionPopover
      id={id}
      label={label}
      value={empty ? clearLabel : (selectedTerms[0]?.name ?? placeholder)}
    >
      {(close) => (
        <TermOptions
          {...source}
          clearLabel={clearLabel}
          excludedTermId={excludedTermId}
          onSelect={(term) => {
            if (term) rememberTerm(term);
            onChange(term ? [term.id] : []);
            close();
          }}
        />
      )}
    </OptionPopover>
  );
}

const chipClassName =
  'inline-flex h-7 items-center gap-1 rounded-md border text-xs transition-colors';

/**
 * Selected terms as removable chips, with an Add button that opens a
 * searchable list where terms are toggled on and off.
 */
export function TermMultiSelect({
  label,
  onChange,
  knownTerms,
  ...source
}: TermPickerProps & {
  label: string;
}) {
  const { t } = useTranslation('content');
  const { selectedTermIds } = source;
  const { selectedTerms, rememberTerm } = useSelectedTerms({
    ...source,
    knownTerms,
  });
  const removeTerm = (termId: string) =>
    onChange(selectedTermIds.filter((id) => id !== termId));

  return (
    <div className="flex flex-wrap gap-1.5">
      {selectedTerms.map((term) => (
        <span
          key={term.id}
          className={cn(chipClassName, 'border-border bg-muted pr-1 pl-2.5')}
        >
          {term.name}
          <button
            type="button"
            aria-label={t('taxonomy.removeTerm', { name: term.name })}
            onClick={() => removeTerm(term.id)}
            className="grid size-5 place-items-center rounded-sm text-muted-foreground hover:bg-accent hover:text-foreground disabled:pointer-events-none"
          >
            <X className="size-3" />
          </button>
        </span>
      ))}
      <Popover>
        <PopoverTrigger asChild>
          <button
            type="button"
            aria-label={t('taxonomy.addTerm', {
              name: label.toLocaleLowerCase(),
            })}
            className={cn(
              chipClassName,
              'border-dashed border-border-strong pr-2.5 pl-1.5 text-muted-foreground hover:bg-accent hover:text-foreground disabled:pointer-events-none disabled:opacity-50',
            )}
          >
            <Plus className="size-3.5" />
            {t('taxonomy.add')}
          </button>
        </PopoverTrigger>
        <PopoverContent className="w-64 overflow-hidden p-0" align="start">
          <TermOptions
            {...source}
            onSelect={(term) => {
              if (!term) return;
              if (selectedTermIds.includes(term.id)) {
                removeTerm(term.id);
                return;
              }
              rememberTerm(term);
              onChange([...selectedTermIds, term.id]);
            }}
          />
        </PopoverContent>
      </Popover>
    </div>
  );
}
