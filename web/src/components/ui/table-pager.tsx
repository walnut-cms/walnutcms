import { CaretLeft, CaretRight } from '@phosphor-icons/react';

import { useTranslation } from 'react-i18next';
import { Button } from './button';

/**
 * The footer under a paged table inside `DataTableFrame`: the visible range on
 * the left and the pager on the right. Rendering it after the table turns the
 * frame into a shell, with this row on the muted fill.
 */
function TablePager({
  page,
  pageSize,
  total,
  rows,
  onPageChange,
}: {
  page: number;
  pageSize: number;
  total: number;
  /**
   * Counted name of the rows, such as `t('rows', { count })` with
   * `rows_zero` "No entries", `rows_one` "{{count}} entry" and `rows_other`
   * "{{count}} entries".
   */
  rows: (count: number) => string;
  onPageChange: (page: number) => void;
}) {
  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const rangeStart = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const rangeEnd = Math.min(page * pageSize, total);
  const { t } = useTranslation();

  return (
    <div
      data-slot="table-pager"
      className="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
    >
      <span className="text-xs text-muted-foreground tabular-nums">
        {total === 0
          ? rows(0)
          : t('pager.range', {
              start: rangeStart,
              end: rangeEnd,
              rows: rows(total),
            })}
      </span>
      {totalPages > 1 && (
        <div className="flex items-center gap-2">
          <Button
            variant="ghost"
            size="sm"
            onClick={() => onPageChange(Math.max(1, page - 1))}
            disabled={page <= 1}
          >
            <CaretLeft className="h-4 w-4" />
            {t('pager.previous')}
          </Button>
          <span className="px-1 text-xs text-muted-foreground tabular-nums">
            {page} / {totalPages}
          </span>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => onPageChange(Math.min(totalPages, page + 1))}
            disabled={page >= totalPages}
          >
            <span>{t('pager.next')}</span>
            <CaretRight className="h-4 w-4" />
          </Button>
        </div>
      )}
    </div>
  );
}

export { TablePager };
