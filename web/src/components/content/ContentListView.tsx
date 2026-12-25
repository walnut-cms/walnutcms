import {
  ArrowDown,
  ArrowsDownUp,
  ArrowUp,
  SlidersHorizontal,
  User,
} from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { TableHead } from '@/components/ui/table';
import type { ContentStats } from '@/hooks/useContent';
import { useFlagPreference } from '@/hooks/usePreference';

const fields = ['title', 'status', 'author', 'updated'] as const;
type Field = (typeof fields)[number];

export function useContentListView(
  key: string,
  sort: string,
  onChange: (sort: string) => void,
) {
  const columns = {
    slug: useFlagPreference(key + ':slug', false),
    status: useFlagPreference(key + ':status', true),
    author: useFlagPreference(key + ':author', false),
    updated: useFlagPreference(key + ':updated', false),
    languages: useFlagPreference(key + ':languages', true),
  };
  const field =
    fields.find((value) => sort === value || sort === '-' + value) ?? 'updated';
  const descending = sort.startsWith('-');
  const orderBy = (next: Field) => {
    const reverse = field === next ? !descending : next === 'updated';
    onChange((reverse ? '-' : '') + next);
  };
  return { columns, field, descending, orderBy };
}

type ListView = ReturnType<typeof useContentListView>;

export function SortHead({
  view,
  field,
  className,
}: {
  view: ListView;
  field: Field;
  className?: string;
}) {
  const { t } = useTranslation('content');
  const active = field === view.field;
  const Direction = view.descending ? ArrowDown : ArrowUp;
  return (
    <TableHead
      className={className}
      aria-sort={
        active ? (view.descending ? 'descending' : 'ascending') : undefined
      }
    >
      <button
        type="button"
        onClick={() => view.orderBy(field)}
        className="group flex h-9 items-center gap-1 rounded-sm tracking-[inherit] uppercase hover:text-foreground focus-visible:outline-ring"
      >
        {t(`list.columns.${field}`)}
        {active ? (
          <Direction className="size-3.5 text-brand" />
        ) : (
          <ArrowsDownUp className="size-3.5 opacity-50 group-hover:opacity-100" />
        )}
      </button>
    </TableHead>
  );
}

export function ViewMenu({
  view,
  localized,
}: {
  view: ListView;
  localized: boolean;
}) {
  const { t } = useTranslation('content');
  const { columns, field, descending, orderBy } = view;
  const Direction = descending ? ArrowDown : ArrowUp;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="outline"
          size="icon"
          aria-label={t('list.view')}
          title={t('list.view')}
        >
          <SlidersHorizontal />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-52">
        <DropdownMenuLabel>{t('list.visible')}</DropdownMenuLabel>
        {(['slug', 'status', 'author', 'updated', 'languages'] as const).map(
          (key) => {
            if (key === 'languages' && !localized) return null;
            const [checked, toggle] = columns[key];
            return (
              <DropdownMenuCheckboxItem
                key={key}
                checked={checked}
                onSelect={(event) => event.preventDefault()}
                onCheckedChange={toggle}
              >
                {key === 'languages'
                  ? t('locales.column')
                  : t(`list.columns.${key}`)}
              </DropdownMenuCheckboxItem>
            );
          },
        )}
        <DropdownMenuSeparator />
        <DropdownMenuLabel>{t('list.sort')}</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={field}>
          {fields.map((key) => (
            <DropdownMenuRadioItem
              key={key}
              value={key}
              onSelect={(event) => {
                event.preventDefault();
                orderBy(key);
              }}
            >
              {t(`list.columns.${key}`)}
              {key === field && (
                <Direction
                  className="ml-auto"
                  aria-label={
                    descending ? t('list.descending') : t('list.ascending')
                  }
                />
              )}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function AuthorFilter({
  authors = [],
  value,
  onChange,
}: {
  authors: ContentStats['authors'];
  value: string;
  onChange: (value: string) => void;
}) {
  const { t } = useTranslation('content');
  const selected = authors.find((author) => author.id === value);
  const label = value
    ? selected?.name || t('list.unknownAuthor')
    : t('list.columns.author');
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="outline"
          size="icon"
          aria-label={`${t('list.filterAuthor')}: ${label}`}
          title={t('list.filterAuthor')}
          className={
            value
              ? 'w-auto max-w-36 border-brand/40 bg-brand-soft px-3 text-violet @max-[25rem]:ml-auto @max-[25rem]:max-w-28'
              : '@max-[25rem]:ml-auto @sm:w-auto @sm:px-3'
          }
        >
          <User />
          <span className={value ? 'truncate' : '@max-sm:hidden'}>{label}</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
          <DropdownMenuRadioItem value="">
            {t('list.allAuthors')}
          </DropdownMenuRadioItem>
          {authors.map((author) => (
            <DropdownMenuRadioItem key={author.id} value={author.id}>
              <span className="truncate">
                {author.name || t('list.unknownAuthor')}
              </span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
