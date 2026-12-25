import { useEffect } from 'react';

/** Return to a valid page after a mutation removes the final visible row.
 * An absent total means the new page hasn't loaded yet. */
export function usePageBounds(
  page: number,
  pageSize: number,
  total: number | undefined,
  setPage: (page: number) => void,
) {
  const lastPage =
    total === undefined ? undefined : Math.max(1, Math.ceil(total / pageSize));
  useEffect(() => {
    if (lastPage !== undefined && page > lastPage) setPage(lastPage);
  }, [page, lastPage, setPage]);
}
